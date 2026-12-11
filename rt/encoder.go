package rt

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

type encoderSpanFrame struct {
	spanIdx        int32
	prevSpan       uint32
	hasBounds      bool
	bounds         geom.RectF
	hasLocalBounds bool
	localBounds    geom.RectF
	localBaseXF    uint16
	opKind         scene.LayerOpKind
	exportOp       scene.LayerOp
}

type clipMetaEntry struct {
	axisRect   bool
	xfIdx      uint16
	dynXFDepth int
	rect       [4]float32 // local-space rect at xfIdx (when axisRect == true)
	parentIdx  int32
	parentMeta int
}

// Encoder populates a reusable FrameSnapshot with GPUScene primitives, transforms,
// clips, hit regions, pointer-free ChannelBinds, accessibility nodes, and viewports
// using zero heap allocations once slice capacities warm up.
type Encoder struct {
	snap             *FrameSnapshot
	curTransform     uint16
	curClip          int32
	curSpan          uint32
	dynamicXFDepth   int
	dynamicClipDepth int
	xfStack          []uint16
	clipStack        []int32
	clipMeta         []clipMetaEntry
	spanStack        []encoderSpanFrame
	metricMap        map[scene.GlyphMetric]uint16
	segMetricSeen    []uint32
	segMetricSlot    []uint16
	segMetricGen     uint32
	curveTable       *scene.CurveTable
	localCurveTbl    *scene.CurveTable
}

// NewEncoder allocates a reusable Encoder for L2 frame building.
func NewEncoder() *Encoder {
	return &Encoder{
		xfStack:   make([]uint16, 0, 16),
		clipStack: make([]int32, 0, 16),
		spanStack: make([]encoderSpanFrame, 0, 16),
	}
}

// Begin resets snap and prepares the root identity transform, empty clip stack,
// and root span for a fresh frame build.
func (e *Encoder) Begin(snap *FrameSnapshot, snapGen uint64, w, h, scale float32, clearColor [4]float32, opaque bool) {
	if snap == nil {
		return
	}
	if scale <= 0 {
		scale = 1
	}
	snap.Reset()
	snap.SnapGen = snapGen
	snap.Opaque = opaque
	sc := &snap.Scene
	sc.SnapGen = snapGen
	sc.LayoutWidth = w
	sc.LayoutHeight = h
	sc.Scale = scale
	sc.ClearColor = clearColor

	// Index 0 in Params is always the reserved sentinel slot.
	sc.Params = append(sc.Params, scene.ParamEntry{})
	// Index 0 in Transforms is always the root identity transform.
	sc.Transforms = append(sc.Transforms, scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, scale, false))
	snap.TransformNodes = append(snap.TransformNodes, TransformNode{Local2D: scene.IdentityTransform()})
	// Index 0 in Spans is the root full-viewport span.
	sc.Spans = append(sc.Spans, scene.SpanDesc{LayerOpIdx: -1, DepthBiasPassA: true, Bounds: geom.RectF{W: float64(w), H: float64(h)}})

	e.snap = snap
	e.curTransform = 0
	e.curClip = scene.ClipNone
	e.curSpan = 0
	e.dynamicXFDepth = 0
	e.dynamicClipDepth = 0
	e.xfStack = e.xfStack[:0]
	e.clipStack = e.clipStack[:0]
	e.clipMeta = e.clipMeta[:0]
	e.spanStack = e.spanStack[:0]
	clear(e.metricMap)
	e.curveTable = nil
	if e.localCurveTbl != nil {
		e.localCurveTbl.Clear()
	}
}

// SetCurveTable attaches an external shared GPU curve table (such as View.svgCurveTbl)
// so calls to InternCurve/EmitCurve deduplicate geometry across segments and frames.
func (e *Encoder) SetCurveTable(tbl *scene.CurveTable) {
	if e == nil {
		return
	}
	e.curveTable = tbl
}

// InternCurve interns a quadratic Bezier contour into the active shared CurveTable
// (or a per-frame deduplicating fallback table copied incrementally into the current
// GPUScene) and returns (shapeID, bbox, shared, ok).
func (e *Encoder) InternCurve(callerKey uint64, autoClose bool, build func(*scene.CurveBuilder)) (shapeID uint16, bbox [4]float32, shared bool, ok bool) {
	if e == nil || e.snap == nil || build == nil {
		return 0, [4]float32{}, false, false
	}
	if e.curveTable != nil {
		id, bb, ok := e.curveTable.Intern(callerKey, autoClose, build)
		return id, bb, true, ok
	}
	if e.localCurveTbl == nil {
		e.localCurveTbl = scene.NewCurveTable()
	}
	tbl := e.localCurveTbl
	prevShapes := len(tbl.Shapes())
	prevSegs := len(tbl.Segs())
	prevBands := len(tbl.Bands())
	prevIdx := len(tbl.Indices())
	id, bb, ok := tbl.Intern(callerKey, autoClose, build)
	if !ok || id == 0 {
		return 0, [4]float32{}, false, false
	}
	sc := &e.snap.Scene
	if shapes := tbl.Shapes(); len(shapes) > prevShapes {
		if len(sc.CurveShapes) == 0 {
			sc.CurveShapes = append(sc.CurveShapes, scene.CurveShapeGPU{})
		}
		shapeOff := uint16(len(sc.CurveShapes) - 1)
		segOff := uint32(len(sc.CurveSegs))
		bandOff := uint32(len(sc.CurveBands))
		idxOff := uint32(len(sc.CurveIndices))
		for _, sh := range shapes[max(prevShapes, 1):] {
			sh.SegStart += segOff - uint32(prevSegs)
			sh.HBandStart += bandOff - uint32(prevBands)
			sh.VBandStart += bandOff - uint32(prevBands)
			sc.CurveShapes = append(sc.CurveShapes, sh)
		}
		sc.CurveSegs = append(sc.CurveSegs, tbl.Segs()[prevSegs:]...)
		for _, b := range tbl.Bands()[prevBands:] {
			b.Start += idxOff - uint32(prevIdx)
			sc.CurveBands = append(sc.CurveBands, b)
		}
		for _, ix := range tbl.Indices()[prevIdx:] {
			sc.CurveIndices = append(sc.CurveIndices, segOff+ix-uint32(prevSegs))
		}
		return id + shapeOff, bb, false, true
	}
	return id, bb, false, true
}

// EmitCurve emits a KindCurve item referencing a shape ID returned by InternCurve.
func (e *Encoder) EmitCurve(shapeID uint16, bbox [4]float32, shared bool, flags scene.ItemFlags, premulColor [4]float32) ItemHandle {
	if e == nil || e.snap == nil || shapeID == 0 || premulColor[3] <= 0 {
		return ItemHandle{}
	}
	aux := uint8(0)
	if shared {
		aux = 1
	}
	return e.EmitItem(
		scene.KindCurve,
		0,
		aux,
		scene.PackXFFlags(e.curTransform, flags),
		[4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]},
		premulColor,
		[4]float32{math.Float32frombits(uint32(shapeID)), 0, 0, 0},
		0,
		bbox,
		scene.BucketUnified,
	)
}

// Snapshot returns the snapshot currently being encoded.
func (e *Encoder) Snapshot() *FrameSnapshot { return e.snap }

// ResolveGlyphMetric interns m into the snapshot's GlyphMetrics table for the current frame.
func (e *Encoder) ResolveGlyphMetric(m scene.GlyphMetric) uint16 {
	if e == nil || e.snap == nil {
		return 0
	}
	if e.metricMap == nil {
		e.metricMap = make(map[scene.GlyphMetric]uint16, 128)
	}
	if idx, ok := e.metricMap[m]; ok {
		return idx
	}
	idx := uint16(len(e.snap.Scene.GlyphMetrics))
	e.snap.Scene.GlyphMetrics = append(e.snap.Scene.GlyphMetrics, m)
	e.metricMap[m] = idx
	return idx
}

// SegmentMark captures Encoder and snapshot slice cursors at the start of a segment.
type SegmentMark struct {
	BaseXF       uint16
	BaseClip     int32
	BaseSpan     uint32
	XFStart      uint16
	ClipStart    int32
	ParamStart   uint32
	GlyphStart   uint32
	BrushStart       uint32
	StopStart        uint32
	ItemStart        uint32
	CustomBindStart  uint16
	CurveShapeStart  uint32
	CurveBandStart   uint32
	CurveIndexStart  uint32
	CurveSegStart    uint32
	SpanStart        int
	LayerOpStart int
	AnchorStart  int
	HitStart     int
	DropStart    int
	BindStart    int
	AccessStart   int
	LayerGeoStart int
	VPStart       int
	CompStart    int
	OvStart      int
	DrvStart     int
}

// MarkSegment records all slice cursors before encoding a segment.
func (e *Encoder) MarkSegment() SegmentMark {
	if e == nil || e.snap == nil {
		return SegmentMark{BaseClip: scene.ClipNone}
	}
	sc := &e.snap.Scene
	return SegmentMark{
		BaseXF:       e.curTransform,
		BaseClip:     e.curClip,
		BaseSpan:     e.curSpan,
		XFStart:      uint16(len(sc.Transforms)),
		ClipStart:    int32(len(sc.Clips)),
		ParamStart:   uint32(len(sc.Params)),
		GlyphStart:   uint32(len(sc.Glyphs)),
		BrushStart:      uint32(len(sc.Brushes)),
		StopStart:       uint32(len(sc.GradStops)),
		ItemStart:       uint32(len(sc.Items)),
		CustomBindStart: uint16(len(sc.CustomBindings)),
		CurveShapeStart: uint32(len(sc.CurveShapes)),
		CurveBandStart:  uint32(len(sc.CurveBands)),
		CurveIndexStart: uint32(len(sc.CurveIndices)),
		CurveSegStart:   uint32(len(sc.CurveSegs)),
		SpanStart:       len(sc.Spans),
		LayerOpStart: len(sc.LayerOps),
		AnchorStart:  len(sc.Anchors),
		HitStart:     len(e.snap.Hits),
		DropStart:    len(e.snap.DropTargets),
		BindStart:    len(e.snap.ChannelBinds),
		AccessStart:   len(e.snap.AccessNodes),
		LayerGeoStart: len(e.snap.LayerGeos),
		VPStart:       len(e.snap.Viewports),
		CompStart:    len(sc.CompositorLayers),
		OvStart:      len(sc.OverlayLayers),
		DrvStart:     len(e.snap.DriverOverlays),
	}
}

func takeSegSlice[T any](dst, src *[]T, start int, truncate bool) {
	if start >= len(*src) {
		return
	}
	if start == 0 && truncate {
		*dst, *src = *src, (*dst)[:0]
		return
	}
	*dst = append((*dst)[:0], (*src)[start:]...)
	if truncate {
		*src = (*src)[:start]
	}
}

// FinishSegment moves or copies all primitives and metadata encoded since m into dst.
// When no layer span is open, per-segment slices are swapped out in O(1) without copying elements.
func (e *Encoder) FinishSegment(m SegmentMark, id SegmentID, originX, originY float32, devOn bool, dst *SegmentDelta) {
	if e == nil || e.snap == nil || dst == nil {
		return
	}
	sc, snap := &e.snap.Scene, e.snap
	dst.Reset()
	dst.ID = id
	dst.DevOn = devOn
	dst.OriginX, dst.OriginY = originX, originY
	dst.BaseXF, dst.BaseClip = m.BaseXF, m.BaseClip
	dst.XFStart, dst.ClipStart = m.XFStart, m.ClipStart
	dst.ParamStart, dst.GlyphStart = m.ParamStart, m.GlyphStart
	dst.BrushStart, dst.StopStart, dst.ItemStart = m.BrushStart, m.StopStart, m.ItemStart
	cShapeStart := m.CurveShapeStart
	if cShapeStart == 0 && len(sc.CurveShapes) > 0 {
		cShapeStart = 1
	}
	cBindStart := m.CustomBindStart
	if cBindStart == 0 && len(sc.CustomBindings) > 0 {
		cBindStart = 1
	}
	dst.CurveShapeStart = cShapeStart
	dst.CustomBindStart = cBindStart
	dst.CurveBandStart = m.CurveBandStart
	dst.CurveIndexStart = m.CurveIndexStart
	dst.CurveSegStart = m.CurveSegStart
	dst.SpanStart, dst.LayerOpStart = int32(m.SpanStart), int32(m.LayerOpStart)
	dst.HasLayerOp = len(sc.LayerOps) > m.LayerOpStart || len(sc.Spans) > m.SpanStart

	canTrunc := len(e.spanStack) == 0 && !dst.HasLayerOp
	nItems := len(sc.Items) - int(m.ItemStart)
	if devOn && len(snap.DevItemToNode) > int(m.ItemStart) && nItems > 0 {
		need := int(m.ItemStart) + nItems
		for len(snap.DevItemToNode) < need {
			snap.DevItemToNode = append(snap.DevItemToNode, 0)
		}
		takeSegSlice(&dst.DevItemToNode, &snap.DevItemToNode, int(m.ItemStart), canTrunc)
	} else if canTrunc && len(snap.DevItemToNode) > int(m.ItemStart) {
		snap.DevItemToNode = snap.DevItemToNode[:m.ItemStart]
	}

	takeSegSlice(&dst.Items, &sc.Items, int(m.ItemStart), canTrunc)
	takeSegSlice(&dst.Bounds, &sc.Bounds, int(m.ItemStart), canTrunc)
	takeSegSlice(&dst.Transforms, &sc.Transforms, int(m.XFStart), false)
	takeSegSlice(&dst.TransformNodes, &snap.TransformNodes, int(m.XFStart), false)
	takeSegSlice(&dst.Clips, &sc.Clips, int(m.ClipStart), false)
	takeSegSlice(&dst.Params, &sc.Params, int(m.ParamStart), canTrunc)
	takeSegSlice(&dst.Brushes, &sc.Brushes, int(m.BrushStart), canTrunc)
	takeSegSlice(&dst.GradStops, &sc.GradStops, int(m.StopStart), canTrunc)
	takeSegSlice(&dst.CustomBindings, &sc.CustomBindings, int(cBindStart), canTrunc && m.CustomBindStart > 0)
	takeSegSlice(&dst.CurveShapes, &sc.CurveShapes, int(cShapeStart), false)
	takeSegSlice(&dst.CurveBands, &sc.CurveBands, int(m.CurveBandStart), false)
	takeSegSlice(&dst.CurveIndices, &sc.CurveIndices, int(m.CurveIndexStart), false)
	takeSegSlice(&dst.CurveSegs, &sc.CurveSegs, int(m.CurveSegStart), false)
	takeSegSlice(&dst.Spans, &sc.Spans, m.SpanStart, false)
	takeSegSlice(&dst.LayerOps, &sc.LayerOps, m.LayerOpStart, false)
	takeSegSlice(&dst.Anchors, &sc.Anchors, m.AnchorStart, canTrunc)
	takeSegSlice(&dst.Hits, &snap.Hits, m.HitStart, canTrunc)
	takeSegSlice(&dst.DropTargets, &snap.DropTargets, m.DropStart, canTrunc)
	takeSegSlice(&dst.ChannelBinds, &snap.ChannelBinds, m.BindStart, canTrunc)
	takeSegSlice(&dst.AccessNodes, &snap.AccessNodes, m.AccessStart, canTrunc)
	takeSegSlice(&dst.AccessGeos, &snap.AccessGeos, m.AccessStart, canTrunc)
	takeSegSlice(&dst.LayerGeos, &snap.LayerGeos, m.LayerGeoStart, canTrunc)
	takeSegSlice(&dst.Viewports, &snap.Viewports, m.VPStart, canTrunc)
	takeSegSlice(&dst.CompositorLayers, &sc.CompositorLayers, m.CompStart, canTrunc)
	takeSegSlice(&dst.OverlayLayers, &sc.OverlayLayers, m.OvStart, canTrunc)
	takeSegSlice(&dst.DriverOverlays, &snap.DriverOverlays, m.DrvStart, canTrunc)

	canShift := len(dst.Transforms) == 0 && len(dst.Clips) == 0 && !dst.HasLayerOp &&
		len(dst.CompositorLayers) == 0 && len(dst.OverlayLayers) == 0 && len(dst.DriverOverlays) == 0
	for i := range dst.Items {
		k, _, _ := scene.UnpackItemKind(dst.Items[i].Kind)
		if k == scene.KindImage {
			dst.HasImages = true
		} else if k == scene.KindCustom {
			dst.HasCustom = true
		}
		if k == scene.KindBezier || k == scene.KindCurve {
			canShift = false
		}
	}
	dst.CanShift = canShift

	takeSegSlice(&dst.Glyphs, &sc.Glyphs, int(m.GlyphStart), canTrunc)
	if len(dst.Glyphs) > 0 && len(sc.GlyphMetrics) > 0 {
		e.segMetricGen++
		if e.segMetricGen == 0 {
			clear(e.segMetricSeen)
			e.segMetricGen = 1
		}
		if need := len(sc.GlyphMetrics); len(e.segMetricSeen) < need {
			if cap(e.segMetricSeen) >= need {
				e.segMetricSeen = e.segMetricSeen[:need]
				e.segMetricSlot = e.segMetricSlot[:need]
			} else {
				e.segMetricSeen = make([]uint32, need)
				e.segMetricSlot = make([]uint16, need)
			}
		}
		for i := range dst.Glyphs {
			gm := dst.Glyphs[i].MetricIdx
			if int(gm) >= len(sc.GlyphMetrics) {
				continue
			}
			if e.segMetricSeen[gm] != e.segMetricGen {
				e.segMetricSeen[gm] = e.segMetricGen
				e.segMetricSlot[gm] = uint16(len(dst.GlyphMetrics))
				dst.GlyphMetrics = append(dst.GlyphMetrics, sc.GlyphMetrics[gm])
			}
			dst.Glyphs[i].MetricIdx = e.segMetricSlot[gm]
		}
	}
}

// SetSegmentContext sets active transform and clip state for standalone dirty-segment encoding.
func (e *Encoder) SetSegmentContext(xfIdx uint16, clipIdx int32, hasAxisClip bool, axisClip [4]float32) {
	if e == nil {
		return
	}
	e.curTransform = xfIdx
	e.curClip = clipIdx
	e.clipMeta = e.clipMeta[:0]
	if hasAxisClip {
		e.clipMeta = append(e.clipMeta, clipMetaEntry{axisRect: true, xfIdx: xfIdx, dynXFDepth: e.dynamicXFDepth, rect: axisClip, parentIdx: scene.ClipNone, parentMeta: -1})
	}
}

// CurrentClipSnap returns the active ClipNode if curClip >= 0.
func (e *Encoder) CurrentClipSnap() (has bool, node scene.ClipNode) {
	if e == nil || e.snap == nil || e.curClip < 0 || int(e.curClip) >= len(e.snap.Scene.Clips) {
		return false, scene.ClipNode{}
	}
	return true, e.snap.Scene.Clips[e.curClip]
}

// AxisClipSnap reports whether the top of the clip stack is a collapsed axis-aligned rect clip at the active transform.
func (e *Encoder) AxisClipSnap() (bool, [4]float32) {
	if e == nil || len(e.clipMeta) == 0 || e.curClip < 0 {
		return false, [4]float32{}
	}
	top := e.clipMeta[len(e.clipMeta)-1]
	if !top.axisRect || top.xfIdx != e.curTransform || top.parentIdx != scene.ClipNone {
		return false, [4]float32{}
	}
	return true, top.rect
}

// BeginStandaloneSegment prepares e to re-encode a single dirty segment with its captured parent XF/Clip
// using canonical local slots (without inserting empty placeholder transforms or clips).
func (e *Encoder) BeginStandaloneSegment(snap *FrameSnapshot, w, h, scale float32, xfIdx uint16, parentXF scene.TransformGPU, clipIdx int32, hasParentClip bool, parentClip scene.ClipNode, axisRect bool, axisClip [4]float32) {
	e.Begin(snap, 0, w, h, scale, [4]float32{}, false)
	if xfIdx != 0 {
		snap.Scene.Transforms = append(snap.Scene.Transforms, parentXF)
		snap.TransformNodes = append(snap.TransformNodes, TransformNodeFromGPU(parentXF, false))
		e.curTransform = 1
	}
	if hasParentClip && clipIdx >= 0 {
		c := parentClip
		c.ParentIdx = scene.ClipNone
		if xfIdx != 0 && c.XFIdx == uint32(xfIdx) {
			c.XFIdx = uint32(e.curTransform)
		} else if c.XFIdx != 0 {
			c.XFIdx = uint32(e.curTransform)
		}
		snap.Scene.Clips = append(snap.Scene.Clips, c)
		e.curClip = 0
		if c.Flags&uint32(scene.ClipFlagAxisRect) != 0 {
			snap.Scene.SceneFlags |= scene.SceneFlagHasAxisRectClips
		}
	}
	if axisRect {
		e.clipMeta = append(e.clipMeta, clipMetaEntry{axisRect: true, xfIdx: e.curTransform, dynXFDepth: e.dynamicXFDepth, rect: axisClip, parentIdx: scene.ClipNone, parentMeta: -1})
	}
}

// ComputeRangeLocalBounds returns the untransformed local-space bounding box of items since itemStart.
func ComputeRangeLocalBounds(sc *scene.GPUScene, itemStart int) (geom.RectF, bool) {
	if sc == nil {
		return geom.RectF{}, false
	}
	var out geom.RectF
	has := false
	for i := itemStart; i < len(sc.Items) && i < len(sc.Bounds); i++ {
		bd := sc.Bounds[i]
		if bd.LX1 <= bd.LX0 || bd.LY1 <= bd.LY0 {
			continue
		}
		lb := geom.RectF{X: float64(bd.LX0), Y: float64(bd.LY0), W: float64(bd.LX1 - bd.LX0), H: float64(bd.LY1 - bd.LY0)}
		if !has {
			out, has = lb, true
		} else {
			out = unionRectF(out, lb)
		}
	}
	return out, has
}

// ComputeRangeScreenBounds returns the projected screen-space bounding box of items/LayerOps since itemStart.
func ComputeRangeScreenBounds(sc *scene.GPUScene, itemStart, layerOpStart int) (geom.RectF, bool) {
	if sc == nil {
		return geom.RectF{}, false
	}
	var out geom.RectF
	has := false
	addRect := func(r geom.RectF) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if !has {
			out, has = r, true
		} else {
			out = unionRectF(out, r)
		}
	}
	for i := itemStart; i < len(sc.Items) && i < len(sc.Bounds); i++ {
		bd := sc.Bounds[i]
		if bd.LX1 <= bd.LX0 || bd.LY1 <= bd.LY0 {
			continue
		}
		xfIdx, _ := scene.UnpackXFFlags(bd.XFFlags)
		lb := geom.RectF{X: float64(bd.LX0), Y: float64(bd.LY0), W: float64(bd.LX1 - bd.LX0), H: float64(bd.LY1 - bd.LY0)}
		if int(xfIdx) < len(sc.Transforms) {
			if pr, ok := scene.ProjectRectH(sc.Transforms[xfIdx], lb); ok {
				addRect(pr)
				continue
			}
		}
		addRect(lb)
	}
	for i := layerOpStart; i < len(sc.LayerOps); i++ {
		addRect(sc.LayerOps[i].Bounds)
	}
	return out, has
}

// AllocParam appends a dynamic GPU parameter slot and returns its ParamID.
func (e *Encoder) AllocParam(entry scene.ParamEntry) scene.ParamID {
	if e.snap == nil {
		return 0
	}
	sc := &e.snap.Scene
	if len(sc.Params) == 0 {
		sc.Params = append(sc.Params, scene.ParamEntry{})
	}
	id := scene.ParamID(len(sc.Params))
	sc.Params = append(sc.Params, entry)
	return id
}

// AllocCustomBinding appends a CustomTexBinding slot in the snapshot and returns its 1-based index.
func (e *Encoder) AllocCustomBinding(bind scene.CustomTexBinding) uint16 {
	if e == nil || e.snap == nil {
		return 0
	}
	sc := &e.snap.Scene
	if len(sc.CustomBindings) == 0 {
		sc.CustomBindings = append(sc.CustomBindings, scene.CustomTexBinding{})
	}
	id := uint16(len(sc.CustomBindings))
	sc.CustomBindings = append(sc.CustomBindings, bind)
	return id
}

// PushTransform2D appends a world-space 2D affine transform, pushes the previous index, and activates the new one.
func (e *Encoder) PushTransform2D(t scene.Transform2D, snapPixels bool) uint16 {
	if e.snap == nil {
		return 0
	}
	xf := scene.TransformGPUFrom2D(t, e.snap.Scene.Scale, snapPixels)
	return e.pushTransformWithNode(xf, TransformNode{Parent: 0, SnapPixels: snapPixels, Local2D: t})
}

// PushLocalTransform2D appends a parent-relative 2D affine TransformNode composed onto CurrentTransform.
func (e *Encoder) PushLocalTransform2D(local scene.Transform2D, snapPixels bool) uint16 {
	if e.snap == nil {
		return 0
	}
	parIdx := e.curTransform
	parGPU := e.snap.Scene.Transforms[parIdx]
	node := TransformNode{Parent: parIdx, SnapPixels: snapPixels, Local2D: local}
	xf := ComposeTransformGPU(parGPU, node, e.snap.Scene.Scale, snapPixels)
	return e.pushTransformWithNode(xf, node)
}

// PushTransformMat4 appends a world-space planar-projected 3D transform and activates it.
func (e *Encoder) PushTransformMat4(m [16]float32, backfaceCull bool) uint16 {
	if e.snap == nil {
		return 0
	}
	xf := scene.TransformGPUFromMat4(m, e.snap.Scene.Scale, backfaceCull)
	return e.pushTransformWithNode(xf, TransformNode{Parent: 0, Is3D: true, BackfaceCull: backfaceCull, LocalMat4: m})
}

// PushLocalTransformMat4 appends a parent-relative 3D TransformNode composed onto CurrentTransform.
func (e *Encoder) PushLocalTransformMat4(m [16]float32, backfaceCull bool) uint16 {
	if e.snap == nil {
		return 0
	}
	parIdx := e.curTransform
	parGPU := e.snap.Scene.Transforms[parIdx]
	node := TransformNode{Parent: parIdx, Is3D: true, BackfaceCull: backfaceCull, LocalMat4: m}
	xf := ComposeTransformGPU(parGPU, node, e.snap.Scene.Scale, false)
	return e.pushTransformWithNode(xf, node)
}

// PushTransformGPU appends xf directly and returns the newly allocated transform index.
func (e *Encoder) PushTransformGPU(xf scene.TransformGPU) uint16 {
	if e.snap == nil {
		return 0
	}
	return e.pushTransformWithNode(xf, TransformNodeFromGPU(xf, false))
}

func (e *Encoder) pushTransformWithNode(xf scene.TransformGPU, node TransformNode) uint16 {
	e.xfStack = append(e.xfStack, e.curTransform)
	idx := uint16(len(e.snap.Scene.Transforms))
	e.snap.Scene.Transforms = append(e.snap.Scene.Transforms, xf)
	e.snap.TransformNodes = append(e.snap.TransformNodes, node)
	e.curTransform = idx
	return idx
}

// PushDynamicScope marks nested emissions as having dynamic transform or dynamic clip ancestry.
func (e *Encoder) PushDynamicScope(dynXF, dynClip bool) {
	if e == nil {
		return
	}
	if dynXF {
		e.dynamicXFDepth++
	}
	if dynClip {
		e.dynamicClipDepth++
	}
}

// PopDynamicScope exits a dynamic transform/clip ancestry scope pushed via PushDynamicScope.
func (e *Encoder) PopDynamicScope(dynXF, dynClip bool) {
	if e == nil {
		return
	}
	if dynXF && e.dynamicXFDepth > 0 {
		e.dynamicXFDepth--
	}
	if dynClip && e.dynamicClipDepth > 0 {
		e.dynamicClipDepth--
	}
}

// DynamicXFDepth returns active dynamic transform nesting depth.
func (e *Encoder) DynamicXFDepth() int {
	if e == nil {
		return 0
	}
	return e.dynamicXFDepth
}

// PopTransform restores the previous transform index from PushTransform*.
func (e *Encoder) PopTransform() {
	n := len(e.xfStack)
	if n == 0 {
		e.curTransform = 0
		return
	}
	e.curTransform = e.xfStack[n-1]
	e.xfStack = e.xfStack[:n-1]
}

// CurrentTransform returns the active transform index.
func (e *Encoder) CurrentTransform() uint16 { return e.curTransform }

func isPixelAlignedClip(r [4]float32, scale float32) bool {
	if scale <= 0 {
		scale = 1
	}
	aligned := func(v float32) bool {
		pv := float64(v * scale)
		return math.Abs(pv-math.Round(pv)) < 1e-3
	}
	return aligned(r[0]) && aligned(r[1]) && aligned(r[0]+r[2]) && aligned(r[1]+r[3])
}

// PushClipRect appends a ClipNode parented to CurrentClip and activates it.
func (e *Encoder) PushClipRect(rect, radii [4]float32, flags uint32) int32 {
	if e.snap == nil {
		return scene.ClipNone
	}
	sc := &e.snap.Scene
	e.clipStack = append(e.clipStack, e.curClip)
	parent := e.curClip
	meta := clipMetaEntry{}
	if e.dynamicClipDepth == 0 && radii == [4]float32{} && flags == 0 {
		pMetaIdx := len(e.clipMeta) - 1
		if e.curTransform == 0 {
			if e.dynamicXFDepth == 0 && isPixelAlignedClip(rect, sc.Scale) && (e.curClip == scene.ClipNone || (pMetaIdx >= 0 && e.clipMeta[pMetaIdx].axisRect && e.clipMeta[pMetaIdx].xfIdx == 0 && e.clipMeta[pMetaIdx].dynXFDepth == 0)) {
				r := rect
				if e.curClip != scene.ClipNone {
					pr := e.clipMeta[pMetaIdx].rect
					x0, y0 := max(r[0], pr[0]), max(r[1], pr[1])
					x1, y1 := min(r[0]+r[2], pr[0]+pr[2]), min(r[1]+r[3], pr[1]+pr[3])
					r = [4]float32{x0, y0, max(x1-x0, 0), max(y1-y0, 0)}
				}
				rect, parent, flags = r, scene.ClipNone, uint32(scene.ClipFlagAxisRect)
				sc.SceneFlags |= scene.SceneFlagHasAxisRectClips
				meta = clipMetaEntry{axisRect: true, xfIdx: 0, dynXFDepth: 0, rect: r, parentIdx: scene.ClipNone, parentMeta: -1}
			}
		} else {
			r := rect
			parMeta := pMetaIdx
			if pMetaIdx >= 0 && e.clipMeta[pMetaIdx].axisRect && e.clipMeta[pMetaIdx].xfIdx == e.curTransform && e.clipMeta[pMetaIdx].dynXFDepth == e.dynamicXFDepth {
				pr := e.clipMeta[pMetaIdx].rect
				x0, y0 := max(r[0], pr[0]), max(r[1], pr[1])
				x1, y1 := min(r[0]+r[2], pr[0]+pr[2]), min(r[1]+r[3], pr[1]+pr[3])
				r = [4]float32{x0, y0, max(x1-x0, 0), max(y1-y0, 0)}
				parent = e.clipMeta[pMetaIdx].parentIdx
				parMeta = e.clipMeta[pMetaIdx].parentMeta
			}
			rect = r
			meta = clipMetaEntry{axisRect: true, xfIdx: e.curTransform, dynXFDepth: e.dynamicXFDepth, rect: r, parentIdx: parent, parentMeta: parMeta}
		}
	}
	e.clipMeta = append(e.clipMeta, meta)
	idx := int32(len(sc.Clips))
	sc.Clips = append(sc.Clips, scene.ClipNode{Rect: rect, Radii: radii, ParentIdx: parent, XFIdx: uint32(e.curTransform), Flags: flags})
	e.curClip = idx
	return idx
}

// PopClip restores the previous clip index.
func (e *Encoder) PopClip() {
	n := len(e.clipStack)
	if n == 0 {
		e.curClip = scene.ClipNone
		e.clipMeta = e.clipMeta[:0]
		return
	}
	e.curClip = e.clipStack[n-1]
	e.clipStack = e.clipStack[:n-1]
	if m := len(e.clipMeta); m > 0 {
		e.clipMeta = e.clipMeta[:m-1]
	}
}

// CurrentClip returns the active clip index (-1 for unclipped).
func (e *Encoder) CurrentClip() int32 { return e.curClip }

// CurrentSpan returns the active span index (0 for root span).
func (e *Encoder) CurrentSpan() uint32 { return e.curSpan }

// LayerDepth returns the active PushLayer/PopLayer nesting depth.
func (e *Encoder) LayerDepth() int {
	if e == nil {
		return 0
	}
	return len(e.spanStack)
}

// PushLayer opens a LayerOp + child SpanDesc for grouped effects, blends, masks, or exports.
func (e *Encoder) PushLayer(op scene.LayerOp) uint32 {
	if e.snap == nil {
		return 0
	}
	sc := &e.snap.Scene
	if int(e.curSpan) < len(sc.Spans) {
		prev := &sc.Spans[e.curSpan]
		if uint32(len(sc.Items)) >= prev.FirstItem {
			prev.ItemCount = uint32(len(sc.Items)) - prev.FirstItem
		}
	}
	spanIdx, opIdx := uint32(len(sc.Spans)), int32(-1)
	if op.Kind != scene.LayerOpExport {
		opIdx = int32(len(sc.LayerOps))
		op.SpanIdx = spanIdx
		sc.LayerOps = append(sc.LayerOps, op)
	}
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: uint32(len(sc.Items)), LayerOpIdx: opIdx, DepthBiasPassA: true, Bounds: op.Bounds})
	e.spanStack = append(e.spanStack, encoderSpanFrame{spanIdx: int32(spanIdx), prevSpan: e.curSpan, hasBounds: op.Bounds.W > 0 && op.Bounds.H > 0, bounds: op.Bounds, localBaseXF: e.curTransform, opKind: op.Kind, exportOp: op})
	e.curSpan = spanIdx
	return spanIdx
}

// LastLayerOpIdx returns the index of the most recently appended LayerOp (-1 if none).
func (e *Encoder) LastLayerOpIdx() int32 {
	if e == nil || e.snap == nil {
		return -1
	}
	return int32(len(e.snap.Scene.LayerOps)) - 1
}

// PopLayer seals the active span, propagates nested layer bounds, appends the closing LayerOp, and opens a continuation span.
func (e *Encoder) PopLayer() {
	if e.snap == nil || len(e.spanStack) == 0 {
		return
	}
	sc := &e.snap.Scene
	top := e.spanStack[len(e.spanStack)-1]
	e.spanStack = e.spanStack[:len(e.spanStack)-1]
	if int(e.curSpan) < len(sc.Spans) {
		cur := &sc.Spans[e.curSpan]
		if uint32(len(sc.Items)) >= cur.FirstItem {
			cur.ItemCount = uint32(len(sc.Items)) - cur.FirstItem
		}
	}
	if top.spanIdx >= 0 && int(top.spanIdx) < len(sc.Spans) {
		sp := &sc.Spans[top.spanIdx]
		if top.hasBounds && top.bounds.W > 0 && top.bounds.H > 0 {
			sp.Bounds = unionRectF(sp.Bounds, top.bounds)
		}
		if sp.LayerOpIdx >= 0 && int(sp.LayerOpIdx) < len(sc.LayerOps) {
			if sp.Bounds.W > 0 && sp.Bounds.H > 0 {
				sc.LayerOps[sp.LayerOpIdx].Bounds = unionRectF(sc.LayerOps[sp.LayerOpIdx].Bounds, sp.Bounds)
			}
			if top.hasLocalBounds && top.localBounds.W > 0 && top.localBounds.H > 0 {
				for gi := len(e.snap.LayerGeos) - 1; gi >= 0; gi-- {
					lg := &e.snap.LayerGeos[gi]
					if int32(lg.OpIdx) == sp.LayerOpIdx {
						lg.Local = unionRectF(lg.Local, top.localBounds)
						break
					}
				}
			}
		}
		if top.opKind == scene.LayerOpExport {
			if sp.Bounds.W > 0 && sp.Bounds.H > 0 {
				top.exportOp.Bounds = unionRectF(top.exportOp.Bounds, sp.Bounds)
			}
			if top.exportOp.ExportOnly {
				top.exportOp.SpanIdx = uint32(top.spanIdx)
				top.exportOp.SpanCount = max(uint32(len(sc.Spans))-uint32(top.spanIdx), 1)
			} else {
				top.exportOp.SpanIdx = uint32(len(sc.Spans))
			}
			opIdx := uint32(len(sc.LayerOps))
			sp.LayerOpIdx = int32(opIdx)
			sc.LayerOps = append(sc.LayerOps, top.exportOp)
			if top.localBaseXF != 0 && top.hasLocalBounds && top.localBounds.W > 0 && top.localBounds.H > 0 {
				e.AddLayerGeo(opIdx, top.localBaseXF, top.localBounds)
			}
		}
	}
	if len(e.spanStack) > 0 {
		parent := &e.spanStack[len(e.spanStack)-1]
		if top.hasBounds && top.bounds.W > 0 && top.bounds.H > 0 {
			if !parent.hasBounds {
				parent.bounds = top.bounds
				parent.hasBounds = true
			} else {
				parent.bounds = unionRectF(parent.bounds, top.bounds)
			}
			if parent.spanIdx >= 0 && int(parent.spanIdx) < len(sc.Spans) {
				sc.Spans[parent.spanIdx].Bounds = unionRectF(sc.Spans[parent.spanIdx].Bounds, parent.bounds)
			}
		}
		if top.hasLocalBounds && top.localBounds.W > 0 && top.localBounds.H > 0 && parent.localBaseXF == top.localBaseXF {
			if !parent.hasLocalBounds {
				parent.localBounds = top.localBounds
				parent.hasLocalBounds = true
			} else {
				parent.localBounds = unionRectF(parent.localBounds, top.localBounds)
			}
		} else if top.hasBounds && top.bounds.W > 0 && top.bounds.H > 0 && int(parent.localBaseXF) < len(sc.Transforms) {
			baseXF := sc.Transforms[parent.localBaseXF]
			if lrx0, lry0, ok0 := scene.UnprojectPoint(baseXF, float32(top.bounds.X), float32(top.bounds.Y)); ok0 {
				if lrx1, lry1, ok1 := scene.UnprojectPoint(baseXF, float32(top.bounds.X+top.bounds.W), float32(top.bounds.Y+top.bounds.H)); ok1 {
					x0, y0 := float64(min(lrx0, lrx1)), float64(min(lry0, lry1))
					x1, y1 := float64(max(lrx0, lrx1)), float64(max(lry0, lry1))
					relR := geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
					if !parent.hasLocalBounds {
						parent.localBounds = relR
						parent.hasLocalBounds = true
					} else {
						parent.localBounds = unionRectF(parent.localBounds, relR)
					}
				}
			}
		}
	}
	nextSpan := uint32(len(sc.Spans))
	if top.opKind == scene.LayerOpPush || top.opKind == scene.LayerOpEffect {
		sc.LayerOps = append(sc.LayerOps, scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: nextSpan})
	} else if top.opKind == scene.LayerOpMaskBegin {
		sc.LayerOps = append(sc.LayerOps, scene.LayerOp{Kind: scene.LayerOpMaskEnd, SpanIdx: nextSpan})
	}
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: uint32(len(sc.Items)), LayerOpIdx: -1, DepthBiasPassA: true})
	e.curSpan = nextSpan
}

func (e *Encoder) resolveClipForLocalBounds(localBounds [4]float32) (clipIdx int32, culled bool) {
	if e.dynamicClipDepth > 0 {
		return e.curClip, false
	}
	curClip, mi := e.curClip, len(e.clipMeta)-1
	for curClip >= 0 && mi >= 0 && e.clipMeta[mi].axisRect && e.clipMeta[mi].xfIdx == e.curTransform && e.clipMeta[mi].dynXFDepth == e.dynamicXFDepth {
		cr := e.clipMeta[mi].rect
		cx0, cy0, cx1, cy1 := cr[0], cr[1], cr[0]+cr[2], cr[1]+cr[3]
		if localBounds[2] <= cx0 || localBounds[0] >= cx1 || localBounds[3] <= cy0 || localBounds[1] >= cy1 {
			return scene.ClipNone, true
		}
		if localBounds[0] >= cx0 && localBounds[1] >= cy0 && localBounds[2] <= cx1 && localBounds[3] <= cy1 {
			curClip = e.clipMeta[mi].parentIdx
			mi = e.clipMeta[mi].parentMeta
			continue
		}
		break
	}
	return curClip, false
}

// EmitItem appends a GPU primitive item and its matching CullBounds in lockstep.
func (e *Encoder) EmitItem(kind scene.ItemKind, paramID scene.ParamID, aux uint8, xfFlags uint32, geom4, color0, param [4]float32, extra0 float32, localBounds [4]float32, psoBucket uint32) ItemHandle {
	if e.snap == nil {
		return ItemHandle{}
	}
	sc := &e.snap.Scene
	if xfFlags == 0 {
		xfFlags = scene.PackXFFlags(e.curTransform, 0)
	}
	clipIdx, culled := e.resolveClipForLocalBounds(localBounds)
	if culled {
		return ItemHandle{}
	}
	slot := uint32(len(sc.Items))
	sc.Items = append(sc.Items, scene.Item{Geom: geom4, Color0: color0, Param: param, Kind: scene.PackItemKind(kind, paramID, aux), ClipIdx: clipIdx, Extra0: extra0, XFFlags: xfFlags})
	sc.Bounds = append(sc.Bounds, scene.CullBounds{LX0: localBounds[0], LY0: localBounds[1], LX1: localBounds[2], LY1: localBounds[3], XFFlags: xfFlags, SpanID: e.curSpan, PSOBucket: psoBucket})
	if kind == scene.KindImage {
		sc.SceneFlags |= scene.SceneFlagHasImages
	} else if kind == scene.KindCustom {
		sc.SceneFlags |= scene.SceneFlagHasCustom
	}
	e.expandActiveSpanBounds(localBounds)
	if int(e.curSpan) < len(sc.Spans) && uint32(len(sc.Items)) >= sc.Spans[e.curSpan].FirstItem {
		sc.Spans[e.curSpan].ItemCount = uint32(len(sc.Items)) - sc.Spans[e.curSpan].FirstItem
	}
	return ItemHandle{Slot: slot, Gen: uint32(e.snap.SnapGen)}
}

func PackRadii4(r [4]float32) (float32, scene.ItemFlags) {
	if r == [4]float32{} {
		return 0, 0
	}
	if r[0] == r[1] && r[1] == r[2] && r[2] == r[3] {
		return max(r[0], 0), 0
	}
	cl := func(v float32) uint32 {
		if v <= 0 {
			return 0
		}
		if v >= 255 {
			return 255
		}
		return uint32(v + 0.5)
	}
	packed := cl(r[0]) | (cl(r[1]) << 8) | (cl(r[2]) << 16) | (cl(r[3]) << 24)
	return math.Float32frombits(packed), scene.FlagRadii4Packed
}

// FillRect emits an analytic rounded-rect item using the active transform and clip.
func (e *Encoder) FillRect(r geom.RectF, radii [4]float32, color [4]float32, paramID scene.ParamID, kind scene.ItemKind, psoBucket uint32) ItemHandle {
	return e.FillRectBorder(r, radii, color, 0, [4]float32{}, paramID, kind, psoBucket)
}

// FillRectBorder emits an analytic rounded-rect with optional fused stroke border using the active transform and clip.
func (e *Encoder) FillRectBorder(r geom.RectF, radii [4]float32, color [4]float32, borderW float32, borderCol [4]float32, paramID scene.ParamID, kind scene.ItemKind, psoBucket uint32) ItemHandle {
	if borderW > 0 && borderCol[3] <= 0 {
		borderW = 0
	}
	return e.FillRectBorderFlags(r, radii, color, borderW, borderCol, paramID, kind, 0, psoBucket)
}

// FillRectBorderFlags emits an analytic rounded-rect with optional fused stroke border and extra item flags (e.g., FlagSquircle, FlagBevel, FlagBorderDashed).
// Unlike FillRectBorder, explicit borderW > 0 is preserved even when borderCol[3] == 0 so hover/reactive bindings can animate alpha from 0.
func (e *Encoder) FillRectBorderFlags(r geom.RectF, radii [4]float32, color [4]float32, borderW float32, borderCol [4]float32, paramID scene.ParamID, kind scene.ItemKind, extraFlags scene.ItemFlags, psoBucket uint32) ItemHandle {
	extra0, flags := PackRadii4(radii)
	flags |= extraFlags
	if e.dynamicClipDepth == 0 && borderW == 0 && extra0 == 0 && extraFlags == 0 && kind == scene.KindRect && paramID == 0 && e.snap != nil {
		if n := len(e.clipMeta); n > 0 && e.curClip >= 0 && e.clipMeta[n-1].axisRect && e.clipMeta[n-1].xfIdx == e.curTransform && e.clipMeta[n-1].dynXFDepth == e.dynamicXFDepth {
			cr := e.clipMeta[n-1].rect
			x0, y0 := max(r.X, float64(cr[0])), max(r.Y, float64(cr[1]))
			x1, y1 := min(r.X+r.W, float64(cr[0]+cr[2])), min(r.Y+r.H, float64(cr[1]+cr[3]))
			if x1 <= x0 || y1 <= y0 {
				return ItemHandle{}
			}
			r = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
		}
	}
	bounds := [4]float32{float32(r.X), float32(r.Y), float32(r.X + r.W), float32(r.Y + r.H)}
	geom4 := [4]float32{float32(r.X), float32(r.Y), float32(r.W), float32(r.H)}
	var param [4]float32
	var aux uint8
	if borderW > 0 {
		param = [4]float32{borderW, borderCol[0], borderCol[1], borderCol[2]}
		aux = scene.PackBorderAlpha(borderCol[3])
	} else if kind == scene.KindRect && color[3] >= 0.999 && flags&(scene.FlagParamColor|scene.FlagSquircle|scene.FlagBevel) == 0 {
		flags |= scene.FlagOpaqueRect
	}
	return e.EmitItem(kind, paramID, aux, scene.PackXFFlags(e.curTransform, flags), geom4, color, param, extra0, bounds, psoBucket)
}

// EmitGlyphRun delegates line-broken 256-glyph chunking to scene.EmitGlyphRunChunks
// and returns the ItemHandle of the first emitted run chunk plus total chunks emitted.
func (e *Encoder) EmitGlyphRun(glyphs []scene.GlyphPosInput, originX, originY float32, color [4]float32, paramID scene.ParamID, psoBucket uint32) (ItemHandle, uint32) {
	if e.snap == nil || len(glyphs) == 0 {
		return ItemHandle{}, 0
	}
	sc := &e.snap.Scene
	first := uint32(len(sc.Items))
	chunks := scene.EmitGlyphRunChunks(sc, glyphs, originX, originY, color, paramID, e.curTransform, e.curClip, e.curSpan, psoBucket)
	if chunks == 0 {
		return ItemHandle{}, 0
	}
	hasClip := len(e.clipMeta) > 0 && e.curClip >= 0
	hasSpan := len(e.spanStack) > 0
	if hasClip || hasSpan {
		for i := first; i < first+chunks; i++ {
			bd := &sc.Bounds[i]
			lb := [4]float32{bd.LX0, bd.LY0, bd.LX1, bd.LY1}
			if hasClip {
				clipIdx, culled := e.resolveClipForLocalBounds(lb)
				if culled {
					bd.LX1 = bd.LX0
					sc.Items[i].ClipIdx = scene.ClipNone
					continue
				}
				sc.Items[i].ClipIdx = clipIdx
			}
			if hasSpan && bd.LX1 > bd.LX0 && bd.LY1 > bd.LY0 {
				e.expandActiveSpanBounds(lb)
			}
		}
	}
	if int(e.curSpan) < len(sc.Spans) && uint32(len(sc.Items)) >= sc.Spans[e.curSpan].FirstItem {
		sc.Spans[e.curSpan].ItemCount = uint32(len(sc.Items)) - sc.Spans[e.curSpan].FirstItem
	}
	return ItemHandle{Slot: first, Gen: uint32(e.snap.SnapGen)}, chunks
}

// AddHit appends a spatial or scrollable hit region bound to the active transform and clip.
func (e *Encoder) AddHit(reg hit.Region) {
	if e.snap == nil || reg.NodeID == 0 {
		return
	}
	reg.XFIdx = e.curTransform
	reg.ClipIdx = e.curClip
	if reg.ScrollChX != 0 || reg.ScrollChY != 0 {
		reg.Flags |= hit.FlagScrollable
	}
	e.snap.Hits = append(e.snap.Hits, reg)
}

// AddDropTarget registers a drop target descriptor for lock-free L1 hit-testing.
func (e *Encoder) AddDropTarget(nodeID uint64, nodeGen uint32, formats []transfer.Format) {
	if e.snap == nil || nodeID == 0 {
		return
	}
	e.snap.DropTargets = append(e.snap.DropTargets, DropTargetDesc{
		NodeID:        nodeID,
		Gen:           nodeGen,
		AcceptFormats: formats,
	})
}

// BindChannel appends a pointer-free L2->L1 ChannelBind edge.
func (e *Encoder) BindChannel(bind ChannelBind) {
	if e.snap == nil {
		return
	}
	e.snap.ChannelBinds = append(e.snap.ChannelBinds, bind)
}

// BindTransientHover declares a zero-idle-cost transient hover/press color lease.
// Idle rows allocate neither a ChannelBank slot nor a GPU ParamID until hovered.
func (e *Encoder) BindTransientHover(item ItemHandle, nodeID uint64, nodeGen uint32, baseParam scene.ParamID, baseColor, hoverColor [4]float32, bounds geom.RectF, stiffness, damping float32) {
	if e.snap == nil || nodeID == 0 {
		return
	}
	if stiffness > 0 && damping <= 0 {
		damping = 34
	}
	e.snap.ChannelBinds = append(e.snap.ChannelBinds, ChannelBind{
		TargetKind: TargetParamColor, EventMask: EventHover, ItemSlot: item.Slot,
		BaseParamID: baseParam, NodeID: nodeID, NodeGen: nodeGen,
		FromColor: baseColor, ToColor: hoverColor,
		SpringStiffness: stiffness, SpringDamping: damping, SpringMass: 1, Bounds: bounds,
	})
}

// AddAnchor records a layout-resolved anchor descriptor for OS flyout/overlay placement.
func (e *Encoder) AddAnchor(nodeID uint64, localRect geom.RectF, zOrder int32, visible bool) {
	if e.snap != nil && nodeID != 0 {
		e.snap.Scene.Anchors = append(e.snap.Scene.Anchors, scene.AnchorDesc{NodeID: nodeID, XFIdx: e.curTransform, ClipIdx: e.curClip, LocalRect: localRect, ZOrder: zOrder, Visible: visible})
	}
}

// AddLayerGeo records layout-local bounds and active transform slot for a pushed LayerOp.
func (e *Encoder) AddLayerGeo(opIdx uint32, xfIdx uint16, local geom.RectF) {
	if e != nil && e.snap != nil && xfIdx != 0 && local.W > 0 && local.H > 0 {
		e.snap.LayerGeos = append(e.snap.LayerGeos, LayerGeo{OpIdx: opIdx, XFIdx: xfIdx, Local: local})
	}
}

func (e *Encoder) AddAccessNode(n input.AccessNode) {
	e.AddAccessNodeAt(n, n.Bounds)
}

func (e *Encoder) AddAccessNodeAt(n input.AccessNode, local geom.RectF) {
	if e.snap != nil {
		e.snap.AccessNodes = append(e.snap.AccessNodes, n)
		e.snap.AccessGeos = append(e.snap.AccessGeos, AccessGeo{NodeID: n.ID, XFIdx: e.curTransform, Local: local})
	}
}
func (e *Encoder) SetAccessFocus(id uint64) {
	if e.snap != nil {
		e.snap.AccessFocus = id
	}
}
func (e *Encoder) AddViewport(vp ViewportWindow) {
	if e.snap != nil {
		e.snap.Viewports = append(e.snap.Viewports, vp)
	}
}
func (e *Encoder) AddCompositorLayer(layer scene.CompositorLayer) {
	if e.snap != nil {
		e.snap.Scene.CompositorLayers = append(e.snap.Scene.CompositorLayers, layer)
	}
}
func (e *Encoder) AddOverlayLayer(layer scene.OverlayLayer) {
	if e.snap != nil {
		e.snap.Scene.OverlayLayers = append(e.snap.Scene.OverlayLayers, layer)
	}
}
func (e *Encoder) AddDriverOverlay(layer scene.DriverOverlayLayer) {
	if e.snap != nil {
		e.snap.DriverOverlays = append(e.snap.DriverOverlays, layer)
	}
}

func (e *Encoder) expandActiveSpanBounds(localBounds [4]float32) {
	n := len(e.spanStack)
	if n == 0 || int(e.curTransform) >= len(e.snap.Scene.Transforms) {
		return
	}
	xf := e.snap.Scene.Transforms[e.curTransform]
	lb := geom.RectF{X: float64(localBounds[0]), Y: float64(localBounds[1]), W: float64(localBounds[2] - localBounds[0]), H: float64(localBounds[3] - localBounds[1])}
	r, ok := scene.ProjectRectH(xf, lb)
	if !ok {
		return
	}
	frame := &e.spanStack[n-1]
	if !frame.hasBounds {
		frame.bounds = r
		frame.hasBounds = true
	} else {
		frame.bounds = unionRectF(frame.bounds, r)
	}
	if e.curTransform == frame.localBaseXF {
		if !frame.hasLocalBounds {
			frame.localBounds = lb
			frame.hasLocalBounds = true
		} else {
			frame.localBounds = unionRectF(frame.localBounds, lb)
		}
	} else if int(frame.localBaseXF) < len(e.snap.Scene.Transforms) {
		baseXF := e.snap.Scene.Transforms[frame.localBaseXF]
		if lrx0, lry0, ok0 := scene.UnprojectPoint(baseXF, float32(r.X), float32(r.Y)); ok0 {
			if lrx1, lry1, ok1 := scene.UnprojectPoint(baseXF, float32(r.X+r.W), float32(r.Y+r.H)); ok1 {
				x0, y0 := float64(min(lrx0, lrx1)), float64(min(lry0, lry1))
				x1, y1 := float64(max(lrx0, lrx1)), float64(max(lry0, lry1))
				relR := geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
				if !frame.hasLocalBounds {
					frame.localBounds = relR
					frame.hasLocalBounds = true
				} else {
					frame.localBounds = unionRectF(frame.localBounds, relR)
				}
			}
		}
	}
	if frame.spanIdx >= 0 && int(frame.spanIdx) < len(e.snap.Scene.Spans) {
		e.snap.Scene.Spans[frame.spanIdx].Bounds = unionRectF(e.snap.Scene.Spans[frame.spanIdx].Bounds, frame.bounds)
	}
}

func unionRectF(a, b geom.RectF) geom.RectF {
	if a.W <= 0 || a.H <= 0 {
		return b
	}
	if b.W <= 0 || b.H <= 0 {
		return a
	}
	x0 := min(a.X, b.X)
	y0 := min(a.Y, b.Y)
	x1 := max(a.X+a.W, b.X+b.W)
	y1 := max(a.Y+a.H, b.Y+b.H)
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}
