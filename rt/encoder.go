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

// Encoder encodes GPUScene primitives, transforms, clips, hit regions, pointer-free
// ChannelBinds, accessibility nodes, and viewports directly into a SceneStore-backed
// SceneTxn (via BeginScene) or into a standalone FrameSnapshot (via Begin, used by
// tests and standalone callers), using zero heap allocations once capacities warm up.
type Encoder struct {
	snap *FrameSnapshot
	txn  *SceneTxn
	seg  *segPayload

	snapGen          uint64
	scale            float32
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
	curveTable       *scene.CurveTable

	// Fallback read-only shared transforms/clips used in incremental (no-shared-table) mode.
	readXFs   []scene.TransformGPU
	readClips []scene.ClipNode
}

// NewEncoder allocates a reusable Encoder for L2 frame building.
func NewEncoder() *Encoder {
	return &Encoder{
		xfStack:   make([]uint16, 0, 16),
		clipStack: make([]int32, 0, 16),
		spanStack: make([]encoderSpanFrame, 0, 16),
	}
}

func (e *Encoder) active() bool {
	return e != nil && (e.seg != nil || e.snap != nil)
}

func (e *Encoder) resetStacks() {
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
}

// Begin resets snap and prepares the root identity transform, empty clip stack,
// and root span for a standalone FrameSnapshot build.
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

	e.txn = nil
	e.seg = nil
	e.readXFs = nil
	e.readClips = nil
	e.snap = snap
	e.snapGen = snapGen
	e.scale = scale
	e.resetStacks()
}

// Scale returns the active device pixel scale factor (>= 1).
func (e *Encoder) Scale() float32 {
	if e != nil && e.scale > 0 {
		return e.scale
	}
	return 1
}

// transforms returns the active frame-global Transforms slice (either from txn, store read-only view, or snap).
func (e *Encoder) transforms() []scene.TransformGPU {
	if e.txn != nil {
		if len(e.txn.Transforms) > 0 {
			return e.txn.Transforms
		}
		return e.readXFs
	}
	if e.snap != nil {
		return e.snap.Scene.Transforms
	}
	return nil
}

// clips returns the active frame-global Clips slice.
func (e *Encoder) clips() []scene.ClipNode {
	if e.txn != nil {
		if len(e.txn.Clips) > 0 {
			return e.txn.Clips
		}
		return e.readClips
	}
	if e.snap != nil {
		return e.snap.Scene.Clips
	}
	return nil
}

// TransformAt returns the transform at idx if present.
func (e *Encoder) TransformAt(idx uint16) (scene.TransformGPU, bool) {
	if e == nil {
		return scene.TransformGPU{}, false
	}
	xfs := e.transforms()
	if int(idx) < len(xfs) {
		return xfs[idx], true
	}
	return scene.TransformGPU{}, false
}

// TransformCount returns the number of transforms in the active frame table.
func (e *Encoder) TransformCount() int {
	if e == nil {
		return 0
	}
	return len(e.transforms())
}

// ClipCount returns the number of clips in the active frame table.
func (e *Encoder) ClipCount() int {
	if e == nil {
		return 0
	}
	return len(e.clips())
}

// ItemCount returns the number of items emitted into the active segment (or snapshot).
func (e *Encoder) ItemCount() int {
	if e == nil {
		return 0
	}
	if e.seg != nil {
		return len(e.seg.Items)
	}
	if e.snap != nil {
		return len(e.snap.Scene.Items)
	}
	return 0
}

// ItemAt returns a pointer to item slot in the active segment (or snapshot), or nil.
func (e *Encoder) ItemAt(slot uint32) *scene.Item {
	if e == nil {
		return nil
	}
	if e.seg != nil {
		if int(slot) < len(e.seg.Items) {
			return &e.seg.Items[slot]
		}
		return nil
	}
	if e.snap != nil && int(slot) < len(e.snap.Scene.Items) {
		return &e.snap.Scene.Items[slot]
	}
	return nil
}

// TagDevItem records nodeID for item slot in dev metadata.
func (e *Encoder) TagDevItem(slot uint32, nodeID uint64) {
	if e == nil {
		return
	}
	var dst *[]uint64
	if e.seg != nil {
		dst = &e.seg.DevItemToNode
	} else if e.snap != nil {
		dst = &e.snap.DevItemToNode
	} else {
		return
	}
	for uint32(len(*dst)) <= slot {
		*dst = append(*dst, 0)
	}
	(*dst)[slot] = nodeID
}

// TagDevItemRange records nodeID for every item in [start, ItemCount()).
func (e *Encoder) TagDevItemRange(start int, nodeID uint64) {
	if e == nil {
		return
	}
	end := e.ItemCount()
	if start >= end {
		return
	}
	var dst *[]uint64
	if e.seg != nil {
		dst = &e.seg.DevItemToNode
	} else if e.snap != nil {
		dst = &e.snap.DevItemToNode
	} else {
		return
	}
	for len(*dst) < end {
		*dst = append(*dst, 0)
	}
	for idx := start; idx < end; idx++ {
		(*dst)[idx] = nodeID
	}
}

// AppendGradStop appends a gradient stop directly into the active segment (or snapshot)
// and returns its local stop index.
func (e *Encoder) AppendGradStop(st scene.GradientStopGPU) uint32 {
	if e == nil {
		return 0
	}
	if e.seg != nil {
		idx := uint32(len(e.seg.GradStops))
		e.seg.GradStops = append(e.seg.GradStops, st)
		return idx
	}
	if e.snap != nil {
		idx := uint32(len(e.snap.Scene.GradStops))
		e.snap.Scene.GradStops = append(e.snap.Scene.GradStops, st)
		return idx
	}
	return 0
}

// GradStopCount returns the number of gradient stops currently encoded in the active segment (or snapshot).
func (e *Encoder) GradStopCount() uint32 {
	if e == nil {
		return 0
	}
	if e.seg != nil {
		return uint32(len(e.seg.GradStops))
	}
	if e.snap != nil {
		return uint32(len(e.snap.Scene.GradStops))
	}
	return 0
}

// AppendBrush appends a gradient BrushGPU directly into the active segment (or snapshot)
// and returns its 1-based brush ID (0 is reserved sentinel).
func (e *Encoder) AppendBrush(b scene.BrushGPU) scene.ParamID {
	if e == nil {
		return 0
	}
	if e.seg != nil {
		// Segment-local brushes are 0-based in seg.Brushes with BrushStart == 1 so ParamID != 0.
		if e.seg.BrushStart == 0 {
			e.seg.BrushStart = 1
		}
		id := scene.ParamID(e.seg.BrushStart + uint32(len(e.seg.Brushes)))
		e.seg.Brushes = append(e.seg.Brushes, b)
		return id
	}
	if e.snap != nil {
		if len(e.snap.Scene.Brushes) == 0 {
			e.snap.Scene.Brushes = append(e.snap.Scene.Brushes, scene.BrushGPU{})
		}
		id := scene.ParamID(len(e.snap.Scene.Brushes))
		e.snap.Scene.Brushes = append(e.snap.Scene.Brushes, b)
		return id
	}
	return 0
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
// and returns (shapeID, bbox, shared, ok). Requires SetCurveTable.
func (e *Encoder) InternCurve(callerKey uint64, autoClose bool, build func(*scene.CurveBuilder)) (shapeID uint16, bbox [4]float32, shared bool, ok bool) {
	if !e.active() || build == nil || e.curveTable == nil {
		return 0, [4]float32{}, false, false
	}
	id, bb, ok := e.curveTable.Intern(callerKey, autoClose, build)
	return id, bb, true, ok
}

// EmitCurve emits a KindCurve item referencing a shape ID returned by InternCurve.
func (e *Encoder) EmitCurve(shapeID uint16, bbox [4]float32, shared bool, flags scene.ItemFlags, premulColor [4]float32) ItemHandle {
	if !e.active() || shapeID == 0 || premulColor[3] <= 0 {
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

// ResolveGlyphMetric interns m into the active segment (or snapshot) GlyphMetrics table.
func (e *Encoder) ResolveGlyphMetric(m scene.GlyphMetric) uint16 {
	if !e.active() {
		return 0
	}
	if e.metricMap == nil {
		e.metricMap = make(map[scene.GlyphMetric]uint16, 128)
	}
	if idx, ok := e.metricMap[m]; ok {
		return idx
	}
	if e.seg != nil {
		idx := uint16(len(e.seg.GlyphMetrics))
		e.seg.GlyphMetrics = append(e.seg.GlyphMetrics, m)
		e.metricMap[m] = idx
		return idx
	}
	idx := uint16(len(e.snap.Scene.GlyphMetrics))
	e.snap.Scene.GlyphMetrics = append(e.snap.Scene.GlyphMetrics, m)
	e.metricMap[m] = idx
	return idx
}

// AllocParam appends a dynamic GPU parameter slot and returns its 1-based ParamID.
func (e *Encoder) AllocParam(entry scene.ParamEntry) scene.ParamID {
	if !e.active() {
		return 0
	}
	if e.seg != nil {
		if e.seg.ParamStart == 0 {
			e.seg.ParamStart = 1
		}
		id := scene.ParamID(e.seg.ParamStart + uint32(len(e.seg.Params)))
		e.seg.Params = append(e.seg.Params, entry)
		return id
	}
	sc := &e.snap.Scene
	if len(sc.Params) == 0 {
		sc.Params = append(sc.Params, scene.ParamEntry{})
	}
	id := scene.ParamID(len(sc.Params))
	sc.Params = append(sc.Params, entry)
	return id
}

// AllocCustomBinding appends a CustomTexBinding slot and returns its 1-based index.
func (e *Encoder) AllocCustomBinding(bind scene.CustomTexBinding) uint16 {
	if !e.active() {
		return 0
	}
	if e.seg != nil {
		if e.seg.CustomBindStart == 0 {
			e.seg.CustomBindStart = 1
		}
		id := e.seg.CustomBindStart + uint16(len(e.seg.CustomBindings))
		e.seg.CustomBindings = append(e.seg.CustomBindings, bind)
		return id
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
	if !e.active() {
		return 0
	}
	xf := scene.TransformGPUFrom2D(t, e.scale, snapPixels)
	return e.pushTransformWithNode(xf, TransformNode{Parent: 0, SnapPixels: snapPixels, Local2D: t})
}

// PushLocalTransform2D appends a parent-relative 2D affine TransformNode composed onto CurrentTransform.
func (e *Encoder) PushLocalTransform2D(local scene.Transform2D, snapPixels bool) uint16 {
	if !e.active() {
		return 0
	}
	parIdx := e.curTransform
	parGPU, ok := e.TransformAt(parIdx)
	if !ok {
		parGPU = scene.TransformGPUFrom2D(scene.IdentityTransform(), e.scale, false)
	}
	node := TransformNode{Parent: parIdx, SnapPixels: snapPixels, Local2D: local}
	xf := ComposeTransformGPU(parGPU, node, e.scale, snapPixels)
	return e.pushTransformWithNode(xf, node)
}

// PushLocalTransformMat4 appends a parent-relative 3D TransformNode composed onto CurrentTransform.
func (e *Encoder) PushLocalTransformMat4(m [16]float32, backfaceCull bool) uint16 {
	if !e.active() {
		return 0
	}
	parIdx := e.curTransform
	parGPU, ok := e.TransformAt(parIdx)
	if !ok {
		parGPU = scene.TransformGPUFrom2D(scene.IdentityTransform(), e.scale, false)
	}
	node := TransformNode{Parent: parIdx, Is3D: true, BackfaceCull: backfaceCull, LocalMat4: m}
	xf := ComposeTransformGPU(parGPU, node, e.scale, false)
	return e.pushTransformWithNode(xf, node)
}

func (e *Encoder) pushTransformWithNode(xf scene.TransformGPU, node TransformNode) uint16 {
	e.xfStack = append(e.xfStack, e.curTransform)
	if e.txn != nil {
		idx := uint16(len(e.txn.Transforms))
		e.txn.Transforms = append(e.txn.Transforms, xf)
		e.txn.TransformNodes = append(e.txn.TransformNodes, node)
		e.curTransform = idx
		return idx
	}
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
	if !e.active() {
		return scene.ClipNone
	}
	e.clipStack = append(e.clipStack, e.curClip)
	parent := e.curClip
	meta := clipMetaEntry{}
	if e.dynamicClipDepth == 0 && radii == [4]float32{} && flags == 0 {
		pMetaIdx := len(e.clipMeta) - 1
		if e.curTransform == 0 {
			if e.dynamicXFDepth == 0 && isPixelAlignedClip(rect, e.scale) && (e.curClip == scene.ClipNone || (pMetaIdx >= 0 && e.clipMeta[pMetaIdx].axisRect && e.clipMeta[pMetaIdx].xfIdx == 0 && e.clipMeta[pMetaIdx].dynXFDepth == 0)) {
				r := rect
				if e.curClip != scene.ClipNone {
					pr := e.clipMeta[pMetaIdx].rect
					x0, y0 := max(r[0], pr[0]), max(r[1], pr[1])
					x1, y1 := min(r[0]+r[2], pr[0]+pr[2]), min(r[1]+r[3], pr[1]+pr[3])
					r = [4]float32{x0, y0, max(x1-x0, 0), max(y1-y0, 0)}
				}
				rect, parent, flags = r, scene.ClipNone, uint32(scene.ClipFlagAxisRect)
				if e.txn != nil {
					e.txn.SceneFlags |= scene.SceneFlagHasAxisRectClips
				} else {
					e.snap.Scene.SceneFlags |= scene.SceneFlagHasAxisRectClips
				}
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
	node := scene.ClipNode{Rect: rect, Radii: radii, ParentIdx: parent, XFIdx: uint32(e.curTransform), Flags: flags}
	if e.txn != nil {
		idx := int32(len(e.txn.Clips))
		e.txn.Clips = append(e.txn.Clips, node)
		e.curClip = idx
		return idx
	}
	idx := int32(len(e.snap.Scene.Clips))
	e.snap.Scene.Clips = append(e.snap.Scene.Clips, node)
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

// CurrentSpan returns the active span index (0 for root/inherited span).
func (e *Encoder) CurrentSpan() uint32 { return e.curSpan }

// LayerDepth returns the active PushLayer/PopLayer nesting depth.
func (e *Encoder) LayerDepth() int {
	if e == nil {
		return 0
	}
	return len(e.spanStack)
}

func (e *Encoder) spansAndOps() (spans *[]scene.SpanDesc, ops *[]scene.LayerOp, layerGeos *[]LayerGeo, spanStart int32) {
	if e.seg != nil {
		return &e.seg.Spans, &e.seg.LayerOps, &e.seg.LayerGeos, e.seg.SpanStart
	}
	return &e.snap.Scene.Spans, &e.snap.Scene.LayerOps, &e.snap.LayerGeos, 0
}

func (e *Encoder) spanPtr(spans []scene.SpanDesc, spanStart int32, spanID uint32) *scene.SpanDesc {
	idx := int(spanID) - int(spanStart)
	if idx >= 0 && idx < len(spans) {
		return &spans[idx]
	}
	return nil
}

// PushLayer opens a LayerOp + child SpanDesc for grouped effects, blends, masks, or exports.
func (e *Encoder) PushLayer(op scene.LayerOp) uint32 {
	if !e.active() {
		return 0
	}
	if e.seg != nil {
		if e.seg.SpanStart == 0 {
			e.seg.SpanStart = 1
		}
		e.seg.HasLayerOp = true
	}
	spans, ops, _, spanStart := e.spansAndOps()
	nItems := uint32(e.ItemCount())
	if prev := e.spanPtr(*spans, spanStart, e.curSpan); prev != nil && nItems >= prev.FirstItem {
		prev.ItemCount = nItems - prev.FirstItem
	}
	spanIdx := uint32(spanStart) + uint32(len(*spans))
	opIdx := int32(-1)
	if op.Kind != scene.LayerOpExport {
		opIdx = int32(len(*ops))
		op.SpanIdx = spanIdx
		*ops = append(*ops, op)
	}
	*spans = append(*spans, scene.SpanDesc{FirstItem: nItems, LayerOpIdx: opIdx, DepthBiasPassA: true, Bounds: op.Bounds})
	e.spanStack = append(e.spanStack, encoderSpanFrame{spanIdx: int32(spanIdx), prevSpan: e.curSpan, hasBounds: op.Bounds.W > 0 && op.Bounds.H > 0, bounds: op.Bounds, localBaseXF: e.curTransform, opKind: op.Kind, exportOp: op})
	e.curSpan = spanIdx
	return spanIdx
}

// LastLayerOpIdx returns the index of the most recently appended LayerOp (-1 if none).
func (e *Encoder) LastLayerOpIdx() int32 {
	if !e.active() {
		return -1
	}
	if e.seg != nil {
		return int32(len(e.seg.LayerOps)) - 1
	}
	return int32(len(e.snap.Scene.LayerOps)) - 1
}

// PopLayer seals the active span, propagates nested layer bounds, appends the closing LayerOp, and opens a continuation span.
func (e *Encoder) PopLayer() {
	if !e.active() || len(e.spanStack) == 0 {
		return
	}
	spans, ops, layerGeos, spanStart := e.spansAndOps()
	nItems := uint32(e.ItemCount())
	top := e.spanStack[len(e.spanStack)-1]
	e.spanStack = e.spanStack[:len(e.spanStack)-1]
	if cur := e.spanPtr(*spans, spanStart, e.curSpan); cur != nil && nItems >= cur.FirstItem {
		cur.ItemCount = nItems - cur.FirstItem
	}
	if top.spanIdx >= 0 {
		if sp := e.spanPtr(*spans, spanStart, uint32(top.spanIdx)); sp != nil {
			if top.hasBounds && top.bounds.W > 0 && top.bounds.H > 0 {
				sp.Bounds = unionRectF(sp.Bounds, top.bounds)
			}
			if sp.LayerOpIdx >= 0 && int(sp.LayerOpIdx) < len(*ops) {
				if sp.Bounds.W > 0 && sp.Bounds.H > 0 {
					(*ops)[sp.LayerOpIdx].Bounds = unionRectF((*ops)[sp.LayerOpIdx].Bounds, sp.Bounds)
				}
				if top.hasLocalBounds && top.localBounds.W > 0 && top.localBounds.H > 0 {
					for gi := len(*layerGeos) - 1; gi >= 0; gi-- {
						lg := &(*layerGeos)[gi]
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
				nextSpanID := uint32(spanStart) + uint32(len(*spans))
				if top.exportOp.ExportOnly {
					top.exportOp.SpanIdx = uint32(top.spanIdx)
					top.exportOp.SpanCount = max(nextSpanID-uint32(top.spanIdx), 1)
				} else {
					top.exportOp.SpanIdx = nextSpanID
				}
				opIdx := uint32(len(*ops))
				sp.LayerOpIdx = int32(opIdx)
				*ops = append(*ops, top.exportOp)
				if top.localBaseXF != 0 && top.hasLocalBounds && top.localBounds.W > 0 && top.localBounds.H > 0 {
					e.AddLayerGeo(opIdx, top.localBaseXF, top.localBounds)
				}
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
			if parent.spanIdx >= 0 {
				if psp := e.spanPtr(*spans, spanStart, uint32(parent.spanIdx)); psp != nil {
					psp.Bounds = unionRectF(psp.Bounds, parent.bounds)
				}
			}
		}
		if top.hasLocalBounds && top.localBounds.W > 0 && top.localBounds.H > 0 && parent.localBaseXF == top.localBaseXF {
			if !parent.hasLocalBounds {
				parent.localBounds = top.localBounds
				parent.hasLocalBounds = true
			} else {
				parent.localBounds = unionRectF(parent.localBounds, top.localBounds)
			}
		} else if top.hasBounds && top.bounds.W > 0 && top.bounds.H > 0 {
			if baseXF, ok := e.TransformAt(parent.localBaseXF); ok {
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
	}
	nextSpan := uint32(spanStart) + uint32(len(*spans))
	if top.opKind == scene.LayerOpPush || top.opKind == scene.LayerOpEffect {
		*ops = append(*ops, scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: nextSpan})
	} else if top.opKind == scene.LayerOpMaskBegin {
		*ops = append(*ops, scene.LayerOp{Kind: scene.LayerOpMaskEnd, SpanIdx: nextSpan})
	}
	*spans = append(*spans, scene.SpanDesc{FirstItem: nItems, LayerOpIdx: -1, DepthBiasPassA: true})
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
	if !e.active() {
		return ItemHandle{}
	}
	if xfFlags == 0 {
		xfFlags = scene.PackXFFlags(e.curTransform, 0)
	}
	clipIdx, culled := e.resolveClipForLocalBounds(localBounds)
	if culled {
		return ItemHandle{}
	}
	it := scene.Item{Geom: geom4, Color0: color0, Param: param, Kind: scene.PackItemKind(kind, paramID, aux), ClipIdx: clipIdx, Extra0: extra0, XFFlags: xfFlags}
	bd := scene.CullBounds{LX0: localBounds[0], LY0: localBounds[1], LX1: localBounds[2], LY1: localBounds[3], XFFlags: xfFlags, SpanID: e.curSpan, PSOBucket: psoBucket}
	var slot uint32
	if e.seg != nil {
		slot = uint32(len(e.seg.Items))
		e.seg.Items = append(e.seg.Items, it)
		e.seg.Bounds = append(e.seg.Bounds, bd)
		if kind == scene.KindImage {
			e.seg.HasImages = true
		} else if kind == scene.KindCustom {
			e.seg.HasCustom = true
		}
		e.expandActiveSpanBounds(localBounds)
		if sp := e.spanPtr(e.seg.Spans, e.seg.SpanStart, e.curSpan); sp != nil && uint32(len(e.seg.Items)) >= sp.FirstItem {
			sp.ItemCount = uint32(len(e.seg.Items)) - sp.FirstItem
		}
		return ItemHandle{Slot: slot, Gen: uint32(e.snapGen)}
	}
	sc := &e.snap.Scene
	slot = uint32(len(sc.Items))
	sc.Items = append(sc.Items, it)
	sc.Bounds = append(sc.Bounds, bd)
	if kind == scene.KindImage {
		sc.SceneFlags |= scene.SceneFlagHasImages
	} else if kind == scene.KindCustom {
		sc.SceneFlags |= scene.SceneFlagHasCustom
	}
	e.expandActiveSpanBounds(localBounds)
	if int(e.curSpan) < len(sc.Spans) && uint32(len(sc.Items)) >= sc.Spans[e.curSpan].FirstItem {
		sc.Spans[e.curSpan].ItemCount = uint32(len(sc.Items)) - sc.Spans[e.curSpan].FirstItem
	}
	return ItemHandle{Slot: slot, Gen: uint32(e.snapGen)}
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
	if e.dynamicClipDepth == 0 && borderW == 0 && extra0 == 0 && extraFlags == 0 && kind == scene.KindRect && paramID == 0 && e.active() {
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

// EmitGlyphRun delegates line-broken chunking to scene.AppendGlyphRunChunks
// and returns the ItemHandle of the first emitted run chunk plus total chunks emitted.
func (e *Encoder) EmitGlyphRun(glyphs []scene.GlyphPosInput, originX, originY float32, color [4]float32, paramID scene.ParamID, psoBucket uint32) (ItemHandle, uint32) {
	if !e.active() || len(glyphs) == 0 {
		return ItemHandle{}, 0
	}
	var items *[]scene.Item
	var bounds *[]scene.CullBounds
	var dstGlyphs *[]scene.GlyphInst
	var metrics []scene.GlyphMetric
	if e.seg != nil {
		items, bounds, dstGlyphs, metrics = &e.seg.Items, &e.seg.Bounds, &e.seg.Glyphs, e.seg.GlyphMetrics
	} else {
		sc := &e.snap.Scene
		items, bounds, dstGlyphs, metrics = &sc.Items, &sc.Bounds, &sc.Glyphs, sc.GlyphMetrics
	}
	first := uint32(len(*items))
	chunks := scene.AppendGlyphRunChunks(items, bounds, dstGlyphs, metrics, glyphs, originX, originY, color, paramID, e.curTransform, e.curClip, e.curSpan, psoBucket)
	if chunks == 0 {
		return ItemHandle{}, 0
	}
	hasClip := len(e.clipMeta) > 0 && e.curClip >= 0
	hasSpan := len(e.spanStack) > 0
	if hasClip || hasSpan {
		for i := first; i < first+chunks; i++ {
			bd := &(*bounds)[i]
			lb := [4]float32{bd.LX0, bd.LY0, bd.LX1, bd.LY1}
			if hasClip {
				clipIdx, culled := e.resolveClipForLocalBounds(lb)
				if culled {
					bd.LX1 = bd.LX0
					(*items)[i].ClipIdx = scene.ClipNone
					continue
				}
				(*items)[i].ClipIdx = clipIdx
			}
			if hasSpan && bd.LX1 > bd.LX0 && bd.LY1 > bd.LY0 {
				e.expandActiveSpanBounds(lb)
			}
		}
	}
	spans, _, _, spanStart := e.spansAndOps()
	if sp := e.spanPtr(*spans, spanStart, e.curSpan); sp != nil && uint32(len(*items)) >= sp.FirstItem {
		sp.ItemCount = uint32(len(*items)) - sp.FirstItem
	}
	return ItemHandle{Slot: first, Gen: uint32(e.snapGen)}, chunks
}

// AddHit appends a spatial or scrollable hit region bound to the active transform and clip.
func (e *Encoder) AddHit(reg hit.Region) {
	if !e.active() || reg.NodeID == 0 {
		return
	}
	reg.XFIdx = e.curTransform
	reg.ClipIdx = e.curClip
	if reg.ScrollChX != 0 || reg.ScrollChY != 0 {
		reg.Flags |= hit.FlagScrollable
	}
	if e.seg != nil {
		e.seg.Hits = append(e.seg.Hits, reg)
		return
	}
	e.snap.Hits = append(e.snap.Hits, reg)
}

// AddDropTarget registers a drop target descriptor for lock-free L1 hit-testing.
func (e *Encoder) AddDropTarget(nodeID uint64, nodeGen uint32, formats []transfer.Format) {
	if !e.active() || nodeID == 0 {
		return
	}
	dt := DropTargetDesc{NodeID: nodeID, Gen: nodeGen, AcceptFormats: formats}
	if e.seg != nil {
		e.seg.DropTargets = append(e.seg.DropTargets, dt)
		return
	}
	e.snap.DropTargets = append(e.snap.DropTargets, dt)
}

// BindChannel appends a pointer-free L2->L1 ChannelBind edge.
func (e *Encoder) BindChannel(bind ChannelBind) {
	if !e.active() {
		return
	}
	if e.seg != nil {
		e.seg.ChannelBinds = append(e.seg.ChannelBinds, bind)
		return
	}
	e.snap.ChannelBinds = append(e.snap.ChannelBinds, bind)
}

// BindTransientHover declares a zero-idle-cost transient hover/press color lease.
// Idle rows allocate neither a ChannelBank slot nor a GPU ParamID until hovered.
func (e *Encoder) BindTransientHover(item ItemHandle, nodeID uint64, nodeGen uint32, _ scene.ParamID, baseColor, hoverColor [4]float32, bounds geom.RectF, stiffness, damping float32) {
	if !e.active() || nodeID == 0 {
		return
	}
	if stiffness > 0 && damping <= 0 {
		damping = 34
	}
	e.BindChannel(ChannelBind{
		TargetKind: TargetParamColor, EventMask: EventHover, ItemSlot: item.Slot,
		NodeID: nodeID, NodeGen: nodeGen,
		FromColor: baseColor, ToColor: hoverColor,
		SpringStiffness: stiffness, SpringDamping: damping, SpringMass: 1, Bounds: bounds,
	})
}

// AddAnchor records a layout-resolved anchor descriptor for OS flyout/overlay placement.
func (e *Encoder) AddAnchor(nodeID uint64, localRect geom.RectF, zOrder int32, visible bool) {
	if !e.active() || nodeID == 0 {
		return
	}
	a := scene.AnchorDesc{NodeID: nodeID, XFIdx: e.curTransform, ClipIdx: e.curClip, LocalRect: localRect, ZOrder: zOrder, Visible: visible}
	if e.seg != nil {
		e.seg.Anchors = append(e.seg.Anchors, a)
		return
	}
	e.snap.Scene.Anchors = append(e.snap.Scene.Anchors, a)
}

// AddLayerGeo records layout-local bounds and active transform slot for a pushed LayerOp.
func (e *Encoder) AddLayerGeo(opIdx uint32, xfIdx uint16, local geom.RectF) {
	if !e.active() || xfIdx == 0 || local.W <= 0 || local.H <= 0 {
		return
	}
	lg := LayerGeo{OpIdx: opIdx, XFIdx: xfIdx, Local: local}
	if e.seg != nil {
		e.seg.LayerGeos = append(e.seg.LayerGeos, lg)
		return
	}
	e.snap.LayerGeos = append(e.snap.LayerGeos, lg)
}

func (e *Encoder) AddAccessNode(n input.AccessNode) {
	e.AddAccessNodeAt(n, n.Bounds)
}

func (e *Encoder) AddAccessNodeAt(n input.AccessNode, local geom.RectF) {
	if !e.active() {
		return
	}
	geo := AccessGeo{NodeID: n.ID, XFIdx: e.curTransform, Local: local}
	if e.seg != nil {
		e.seg.AccessNodes = append(e.seg.AccessNodes, n)
		e.seg.AccessGeos = append(e.seg.AccessGeos, geo)
		return
	}
	e.snap.AccessNodes = append(e.snap.AccessNodes, n)
	e.snap.AccessGeos = append(e.snap.AccessGeos, geo)
}

func (e *Encoder) AddViewport(vp ViewportWindow) {
	if !e.active() {
		return
	}
	if e.seg != nil {
		e.seg.Viewports = append(e.seg.Viewports, vp)
		return
	}
	e.snap.Viewports = append(e.snap.Viewports, vp)
}

// AddCompositorLayer appends a promoted OS compositor layer bound to the active transform when XFIdx == 0.
func (e *Encoder) AddCompositorLayer(layer scene.CompositorLayer) {
	if !e.active() {
		return
	}
	if layer.XFIdx == 0 {
		layer.XFIdx = e.curTransform
	}
	if e.txn != nil {
		e.txn.HasOSLayers = true
		e.txn.CompositorLayers = append(e.txn.CompositorLayers, layer)
		return
	}
	e.snap.Scene.CompositorLayers = append(e.snap.Scene.CompositorLayers, layer)
}

// AddOverlayLayer appends a floating OS overlay candidate bound to the active transform.
func (e *Encoder) AddOverlayLayer(layer scene.OverlayLayer) {
	if !e.active() {
		return
	}
	localRect, localClip := layer.Rect, layer.Clip
	if e.curTransform != 0 {
		if xf, ok := e.TransformAt(e.curTransform); ok {
			if pr, okP := scene.ProjectRectH(xf, localRect); okP {
				layer.Rect = pr
			}
			if localClip.W > 0 && localClip.H > 0 {
				if pr, okP := scene.ProjectRectH(xf, localClip); okP {
					layer.Clip = pr
				}
			}
		}
	}
	if e.txn != nil {
		e.txn.HasOSLayers = true
		idx := uint32(len(e.txn.OverlayLayers))
		e.txn.OverlayLayers = append(e.txn.OverlayLayers, layer)
		if e.curTransform != 0 {
			e.txn.OverlayGeos = append(e.txn.OverlayGeos, OverlayGeo{LayerIdx: idx, XFIdx: e.curTransform, LocalRect: localRect, LocalClip: localClip})
		}
		return
	}
	idx := uint32(len(e.snap.Scene.OverlayLayers))
	e.snap.Scene.OverlayLayers = append(e.snap.Scene.OverlayLayers, layer)
	if e.curTransform != 0 {
		e.snap.OverlayGeos = append(e.snap.OverlayGeos, OverlayGeo{LayerIdx: idx, XFIdx: e.curTransform, LocalRect: localRect, LocalClip: localClip})
	}
}

// AddDriverOverlay appends a driver-animated overlay layer bound to the active transform when XFIdx == 0.
func (e *Encoder) AddDriverOverlay(layer scene.DriverOverlayLayer) {
	if !e.active() {
		return
	}
	if layer.XFIdx == 0 {
		layer.XFIdx = e.curTransform
	}
	if e.txn != nil {
		e.txn.HasOSLayers = true
		e.txn.DriverOverlays = append(e.txn.DriverOverlays, layer)
		return
	}
	e.snap.DriverOverlays = append(e.snap.DriverOverlays, layer)
}

func (e *Encoder) expandActiveSpanBounds(localBounds [4]float32) {
	n := len(e.spanStack)
	if n == 0 {
		return
	}
	xf, okXF := e.TransformAt(e.curTransform)
	if !okXF {
		return
	}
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
	} else if baseXF, okB := e.TransformAt(frame.localBaseXF); okB {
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
	if frame.spanIdx >= 0 {
		spans, _, _, spanStart := e.spansAndOps()
		if sp := e.spanPtr(*spans, spanStart, uint32(frame.spanIdx)); sp != nil {
			sp.Bounds = unionRectF(sp.Bounds, frame.bounds)
		}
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
