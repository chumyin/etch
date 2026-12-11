package rt

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

// SegmentMark captures Encoder and snapshot slice cursors at the start of a segment.
type SegmentMark struct {
	BaseXF          uint16
	BaseClip        int32
	BaseSpan        uint32
	ParamStart      uint32
	GlyphStart      uint32
	BrushStart      uint32
	StopStart       uint32
	ItemStart       uint32
	CustomBindStart uint16
	SpanStart       int
	LayerOpStart    int
	AnchorStart     int
	HitStart        int
	DropStart       int
	BindStart       int
	AccessStart     int
	LayerGeoStart   int
	VPStart         int
}

// MarkSegment records all slice cursors before encoding a segment.
func (e *Encoder) MarkSegment() SegmentMark {
	if e == nil || e.snap == nil {
		return SegmentMark{BaseClip: scene.ClipNone}
	}
	sc := &e.snap.Scene
	return SegmentMark{
		BaseXF:          e.curTransform,
		BaseClip:        e.curClip,
		BaseSpan:        e.curSpan,
		ParamStart:      uint32(len(sc.Params)),
		GlyphStart:      uint32(len(sc.Glyphs)),
		BrushStart:      uint32(len(sc.Brushes)),
		StopStart:       uint32(len(sc.GradStops)),
		ItemStart:       uint32(len(sc.Items)),
		CustomBindStart: uint16(len(sc.CustomBindings)),
		SpanStart:       len(sc.Spans),
		LayerOpStart:    len(sc.LayerOps),
		AnchorStart:     len(sc.Anchors),
		HitStart:        len(e.snap.Hits),
		DropStart:       len(e.snap.DropTargets),
		BindStart:       len(e.snap.ChannelBinds),
		AccessStart:     len(e.snap.AccessNodes),
		LayerGeoStart:   len(e.snap.LayerGeos),
		VPStart:         len(e.snap.Viewports),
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
	dst.ParamStart, dst.GlyphStart = m.ParamStart, m.GlyphStart
	dst.BrushStart, dst.StopStart, dst.ItemStart = m.BrushStart, m.StopStart, m.ItemStart
	cBindStart := m.CustomBindStart
	if cBindStart == 0 && len(sc.CustomBindings) > 0 {
		cBindStart = 1
	}
	dst.CustomBindStart = cBindStart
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
	takeSegSlice(&dst.Params, &sc.Params, int(m.ParamStart), canTrunc)
	takeSegSlice(&dst.Brushes, &sc.Brushes, int(m.BrushStart), canTrunc)
	takeSegSlice(&dst.GradStops, &sc.GradStops, int(m.StopStart), canTrunc)
	takeSegSlice(&dst.CustomBindings, &sc.CustomBindings, int(cBindStart), canTrunc && m.CustomBindStart > 0)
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

	for i := range dst.Items {
		k, _, _ := scene.UnpackItemKind(dst.Items[i].Kind)
		if k == scene.KindImage {
			dst.HasImages = true
		} else if k == scene.KindCustom {
			dst.HasCustom = true
		}
	}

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
