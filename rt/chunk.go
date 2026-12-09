package rt

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

// ChunkMark captures Encoder and FrameSnapshot slice cursors at the start of a scope.
type ChunkMark struct {
	BaseXF       uint16
	BaseClip     int32
	BaseSpan     uint32
	XFStart      uint16
	ClipStart    int32
	ParamStart   uint32
	GlyphStart   uint32
	MetricStart  int
	BrushStart   uint32
	StopStart    uint32
	ItemStart    uint32
	AnchorStart  int
	HitStart     int
	BindStart    int
	AccessStart  int
	VPStart      int
	LayerOpStart int
	SpanStart    int
	CompStart    int
	OvStart      int
	DrvStart     int
	HadCustom    bool
}

// SceneChunk stores a self-contained, relocatable snapshot slice for a leaf Scope.
type SceneChunk struct {
	Valid     bool
	HasBounds bool
	Bounds    geom.RectF
	HasImages bool
	Skipped   bool
	HasClip   bool
	Clip      geom.RectF
	Scale     float32
	AbsX      float32
	AbsY      float32
	MinZ      int32
	AccessOn  bool
	DevOn     bool

	ParentXF        scene.TransformGPU
	HasParentClip   bool
	ParentClipRect  [4]float32
	ParentClipRadii [4]float32
	ParentClipFlags uint32
	ParentClipXF    scene.TransformGPU

	baseXF     uint16
	baseClip   int32
	xfStart    uint16
	clipStart  int32
	paramStart uint32
	glyphStart uint32
	brushStart uint32
	stopStart  uint32
	itemStart  uint32

	items        []scene.Item
	boundsArr    []scene.CullBounds
	xforms       []scene.TransformGPU
	clips        []scene.ClipNode
	params       []scene.ParamEntry
	glyphs       []scene.GlyphInst
	metrics      []scene.GlyphMetric
	brushes      []scene.BrushGPU
	gradStops    []scene.GradientStopGPU
	anchors      []scene.AnchorDesc
	hits         []hit.Region
	binds        []ChannelBind
	accessNodes  []input.AccessNode
	viewports    []ViewportWindow
	devItemNodes []uint64
}

// ResolveGlyphMetric deduplicates m within the active frame snapshot and returns its metric index.
func (e *Encoder) ResolveGlyphMetric(m scene.GlyphMetric) uint16 {
	if e == nil || e.snap == nil {
		return 0
	}
	if mIdx, ok := e.metricMap[m]; ok {
		return mIdx
	}
	if e.metricMap == nil {
		e.metricMap = make(map[scene.GlyphMetric]uint16, 64)
	}
	sc := &e.snap.Scene
	mIdx := uint16(len(sc.GlyphMetrics))
	sc.GlyphMetrics = append(sc.GlyphMetrics, m)
	e.metricMap[m] = mIdx
	return mIdx
}

// MarkChunk records the current Encoder and FrameSnapshot cursors before encoding a scope.
func (e *Encoder) MarkChunk() ChunkMark {
	sc := &e.snap.Scene
	return ChunkMark{
		BaseXF:       e.curTransform,
		BaseClip:     e.curClip,
		BaseSpan:     e.curSpan,
		XFStart:      uint16(len(sc.Transforms)),
		ClipStart:    int32(len(sc.Clips)),
		ParamStart:   uint32(len(sc.Params)),
		GlyphStart:   uint32(len(sc.Glyphs)),
		MetricStart:  len(sc.GlyphMetrics),
		BrushStart:   uint32(len(sc.Brushes)),
		StopStart:    uint32(len(sc.GradStops)),
		ItemStart:    uint32(len(sc.Items)),
		AnchorStart:  len(sc.Anchors),
		HitStart:     len(e.snap.Hits),
		BindStart:    len(e.snap.ChannelBinds),
		AccessStart:  len(e.snap.AccessNodes),
		VPStart:      len(e.snap.Viewports),
		LayerOpStart: len(sc.LayerOps),
		SpanStart:    len(sc.Spans),
		CompStart:    len(sc.CompositorLayers),
		OvStart:      len(sc.OverlayLayers),
		DrvStart:     len(e.snap.DriverOverlays),
		HadCustom:    sc.SceneFlags&scene.SceneFlagHasCustom != 0,
	}
}

func (e *Encoder) currentClipSnap() (has bool, rect, radii [4]float32, flags uint32, xf scene.TransformGPU) {
	sc := &e.snap.Scene
	if e.curClip < 0 || int(e.curClip) >= len(sc.Clips) {
		return false, [4]float32{}, [4]float32{}, 0, scene.TransformGPU{}
	}
	cn := sc.Clips[e.curClip]
	if int(cn.XFIdx) < len(sc.Transforms) {
		xf = sc.Transforms[cn.XFIdx]
	}
	return true, cn.Rect, cn.Radii, cn.Flags, xf
}

// ComputeChunkScreenBounds returns the projected screen-space bounding box of items/LayerOps since itemStart.
func ComputeChunkScreenBounds(sc *scene.GPUScene, itemStart, layerOpStart int) (geom.RectF, bool) {
	var u geom.RectF
	addRect := func(pr geom.RectF) {
		if pr.W <= 0 || pr.H <= 0 {
			return
		}
		if u.W <= 0 || u.H <= 0 {
			u = pr
			return
		}
		x0, y0 := min(u.X, pr.X), min(u.Y, pr.Y)
		x1, y1 := max(u.X+u.W, pr.X+pr.W), max(u.Y+u.H, pr.Y+pr.H)
		u = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	for i := itemStart; i < len(sc.Bounds); i++ {
		b := sc.Bounds[i]
		lb := geom.RectF{X: float64(b.LX0), Y: float64(b.LY0), W: float64(b.LX1 - b.LX0), H: float64(b.LY1 - b.LY0)}
		xfIdx, _ := scene.UnpackXFFlags(b.XFFlags)
		if int(xfIdx) < len(sc.Transforms) {
			if proj, ok := scene.ProjectRectH(sc.Transforms[xfIdx], lb); ok {
				lb = proj
			}
		}
		addRect(lb)
	}
	for i := layerOpStart; i < len(sc.LayerOps); i++ {
		op := sc.LayerOps[i]
		if op.Bounds.W > 0 && op.Bounds.H > 0 {
			pad := float64(op.EffectPad)
			addRect(geom.RectF{X: op.Bounds.X - pad, Y: op.Bounds.Y - pad, W: op.Bounds.W + 2*pad, H: op.Bounds.H + 2*pad})
		}
	}
	return u, u.W > 0 && u.H > 0
}

// CanSpliceChunk reports whether ch can be replayed verbatim under the current Encoder & layout context.
func (e *Encoder) CanSpliceChunk(ch *SceneChunk, absX, absY float32, minZ int32, hasClip bool, clip geom.RectF, accessOn, devOn bool) bool {
	if e == nil || e.snap == nil || ch == nil || !ch.Valid {
		return false
	}
	sc := &e.snap.Scene
	if ch.Scale != sc.Scale || ch.AbsX != absX || ch.AbsY != absY || ch.MinZ != minZ || ch.AccessOn != accessOn || ch.DevOn != devOn {
		return false
	}
	if int(e.curTransform) >= len(sc.Transforms) || ch.ParentXF != sc.Transforms[e.curTransform] {
		return false
	}
	hasPC, pRect, pRadii, pFlags, pXF := e.currentClipSnap()
	if hasPC != ch.HasParentClip || (hasPC && (pRect != ch.ParentClipRect || pRadii != ch.ParentClipRadii || pFlags != ch.ParentClipFlags || pXF != ch.ParentClipXF)) {
		return false
	}
	if !hasClip && !ch.HasClip {
		return true
	}
	if hasClip != ch.HasClip {
		return false
	}
	if ch.Clip == clip {
		return true
	}
	return !ch.Skipped && (!ch.HasBounds || (ch.Bounds.X >= clip.X && ch.Bounds.Y >= clip.Y && ch.Bounds.X+ch.Bounds.W <= clip.X+clip.W && ch.Bounds.Y+ch.Bounds.H <= clip.Y+clip.H))
}

// CaptureChunk records emitted primitives and metadata since m into ch if eligible for caching.
func (e *Encoder) CaptureChunk(ch *SceneChunk, m ChunkMark, absX, absY float32, minZ int32, hasClip bool, clip geom.RectF, skipped, accessOn, devOn, cacheable bool) {
	if e == nil || e.snap == nil || ch == nil {
		return
	}
	sc := &e.snap.Scene
	ch.Bounds, ch.HasBounds = ComputeChunkScreenBounds(sc, int(m.ItemStart), m.LayerOpStart)
	hasCustomNow := !m.HadCustom && sc.SceneFlags&scene.SceneFlagHasCustom != 0
	if !cacheable || m.BaseSpan != 0 || e.curSpan != 0 || hasCustomNow ||
		len(sc.LayerOps) != m.LayerOpStart || len(sc.Spans) != m.SpanStart ||
		len(sc.CompositorLayers) != m.CompStart || len(sc.OverlayLayers) != m.OvStart ||
		len(e.snap.DriverOverlays) != m.DrvStart {
		ch.Valid = false
		return
	}
	ch.Scale, ch.AbsX, ch.AbsY, ch.MinZ = sc.Scale, absX, absY, minZ
	ch.HasClip, ch.Clip, ch.Skipped, ch.AccessOn, ch.DevOn = hasClip, clip, skipped, accessOn, devOn
	if int(m.BaseXF) < len(sc.Transforms) {
		ch.ParentXF = sc.Transforms[m.BaseXF]
	} else {
		ch.ParentXF = scene.TransformGPU{}
	}
	ch.HasParentClip, ch.ParentClipRect, ch.ParentClipRadii, ch.ParentClipFlags, ch.ParentClipXF = e.currentClipSnap()
	ch.baseXF, ch.baseClip, ch.xfStart, ch.clipStart = m.BaseXF, m.BaseClip, m.XFStart, m.ClipStart
	ch.paramStart, ch.glyphStart, ch.brushStart, ch.stopStart, ch.itemStart = m.ParamStart, m.GlyphStart, m.BrushStart, m.StopStart, m.ItemStart

	ch.items = append(ch.items[:0], sc.Items[m.ItemStart:]...)
	ch.boundsArr = append(ch.boundsArr[:0], sc.Bounds[m.ItemStart:]...)
	ch.xforms = append(ch.xforms[:0], sc.Transforms[m.XFStart:]...)
	ch.clips = append(ch.clips[:0], sc.Clips[m.ClipStart:]...)
	ch.params = append(ch.params[:0], sc.Params[m.ParamStart:]...)
	ch.brushes = append(ch.brushes[:0], sc.Brushes[m.BrushStart:]...)
	ch.gradStops = append(ch.gradStops[:0], sc.GradStops[m.StopStart:]...)
	ch.anchors = append(ch.anchors[:0], sc.Anchors[m.AnchorStart:]...)
	ch.hits = append(ch.hits[:0], e.snap.Hits[m.HitStart:]...)
	ch.binds = append(ch.binds[:0], e.snap.ChannelBinds[m.BindStart:]...)
	ch.accessNodes = append(ch.accessNodes[:0], e.snap.AccessNodes[m.AccessStart:]...)
	ch.viewports = append(ch.viewports[:0], e.snap.Viewports[m.VPStart:]...)

	ch.HasImages = false
	for i := range ch.items {
		if k, _, _ := scene.UnpackItemKind(ch.items[i].Kind); k == scene.KindImage {
			ch.HasImages = true
			break
		}
	}
	ch.glyphs = append(ch.glyphs[:0], sc.Glyphs[m.GlyphStart:]...)
	ch.metrics = ch.metrics[:0]
	for i := range ch.glyphs {
		gm := ch.glyphs[i].MetricIdx
		if int(gm) >= len(sc.GlyphMetrics) {
			ch.Valid = false
			return
		}
		met := sc.GlyphMetrics[gm]
		loc := -1
		for k := range ch.metrics {
			if ch.metrics[k] == met {
				loc = k
				break
			}
		}
		if loc < 0 {
			loc = len(ch.metrics)
			ch.metrics = append(ch.metrics, met)
		}
		ch.glyphs[i].MetricIdx = uint16(loc)
	}
	if devOn {
		n := len(ch.items)
		if cap(ch.devItemNodes) < n {
			ch.devItemNodes = make([]uint64, n)
		} else {
			ch.devItemNodes = ch.devItemNodes[:n]
			clear(ch.devItemNodes)
		}
		if len(e.snap.DevItemToNode) > int(m.ItemStart) {
			copy(ch.devItemNodes, e.snap.DevItemToNode[m.ItemStart:min(len(e.snap.DevItemToNode), int(m.ItemStart)+n)])
		}
	} else {
		ch.devItemNodes = ch.devItemNodes[:0]
	}
	ch.Valid = true
}

func rebaseChunkXF(xf, baseXF, curXF, xfOff, xfStart uint16) uint16 {
	if xf == baseXF {
		return curXF
	}
	return xfOff + (xf - xfStart)
}

func rebaseChunkClip(clip, baseClip, curClip, clipOff, clipStart int32) int32 {
	if clip == baseClip {
		return curClip
	}
	if clip < 0 {
		return scene.ClipNone
	}
	return clipOff + (clip - clipStart)
}

// SpliceChunk appends ch into e's active FrameSnapshot, rebasing all internal scene indices.
func (e *Encoder) SpliceChunk(ch *SceneChunk) {
	if e == nil || e.snap == nil || ch == nil {
		return
	}
	sc, snap := &e.snap.Scene, e.snap
	curXF, curClip, curSpan := e.curTransform, e.curClip, e.curSpan
	xfOff, clipOff := uint16(len(sc.Transforms)), int32(len(sc.Clips))
	paramOff, glyphOff := uint32(len(sc.Params)), uint32(len(sc.Glyphs))
	brushOff, stopOff, itemOff := uint32(len(sc.Brushes)), uint32(len(sc.GradStops)), uint32(len(sc.Items))
	rXF := func(xf uint16) uint16 { return rebaseChunkXF(xf, ch.baseXF, curXF, xfOff, ch.xfStart) }
	rClip := func(cl int32) int32 { return rebaseChunkClip(cl, ch.baseClip, curClip, clipOff, ch.clipStart) }

	sc.Transforms = append(sc.Transforms, ch.xforms...)
	for i, base := 0, len(sc.Clips); i < len(ch.clips); i++ {
		if i == 0 {
			sc.Clips = append(sc.Clips, ch.clips...)
		}
		sc.Clips[base+i].ParentIdx = rClip(sc.Clips[base+i].ParentIdx)
		sc.Clips[base+i].XFIdx = uint32(rXF(uint16(sc.Clips[base+i].XFIdx)))
	}
	sc.Params = append(sc.Params, ch.params...)
	sc.GradStops = append(sc.GradStops, ch.gradStops...)
	for i, base := 0, len(sc.Brushes); i < len(ch.brushes); i++ {
		if i == 0 {
			sc.Brushes = append(sc.Brushes, ch.brushes...)
		}
		if sc.Brushes[base+i].Flags&scene.BrushFlagMultiStop != 0 && len(ch.gradStops) > 0 {
			oldStop := uint32((sc.Brushes[base+i].Flags >> 8) & 0xFFFF)
			sc.Brushes[base+i].Flags = scene.PackMultiStopBrushFlags(sc.Brushes[base+i].Flags, uint16(stopOff+(oldStop-ch.stopStart)), uint8(sc.Brushes[base+i].Flags>>24))
		}
	}
	if len(ch.metrics) > 0 {
		if cap(e.metricRemap) < len(ch.metrics) {
			e.metricRemap = make([]uint16, len(ch.metrics))
		} else {
			e.metricRemap = e.metricRemap[:len(ch.metrics)]
		}
		for i := range ch.metrics {
			e.metricRemap[i] = e.ResolveGlyphMetric(ch.metrics[i])
		}
	}
	for i, base := 0, len(sc.Glyphs); i < len(ch.glyphs); i++ {
		if i == 0 {
			sc.Glyphs = append(sc.Glyphs, ch.glyphs...)
		}
		sc.Glyphs[base+i].MetricIdx = e.metricRemap[sc.Glyphs[base+i].MetricIdx]
	}
	if len(ch.items) > 0 {
		base := len(sc.Items)
		sc.Items = append(sc.Items, ch.items...)
		sc.Bounds = append(sc.Bounds, ch.boundsArr...)
		for i := base; i < len(sc.Items); i++ {
			it, bd := &sc.Items[i], &sc.Bounds[i]
			oldXF, fl := scene.UnpackXFFlags(it.XFFlags)
			newXFFlags := scene.PackXFFlags(rXF(oldXF), fl)
			it.XFFlags, it.ClipIdx, bd.XFFlags, bd.SpanID = newXFFlags, rClip(it.ClipIdx), newXFFlags, curSpan
			kind, pid, aux := scene.UnpackItemKind(it.Kind)
			if kind == scene.KindGlyphRun {
				it.Param[0] = math.Float32frombits(glyphOff + (math.Float32bits(it.Param[0]) - ch.glyphStart))
			} else if kind == scene.KindGradient {
				newBIdx := brushOff + (uint32(it.Extra0) - ch.brushStart)
				it.Extra0, aux = float32(newBIdx), uint8(newBIdx&0xff)
			}
			if kind != scene.KindImage && kind != scene.KindCustom && pid != 0 && len(ch.params) > 0 {
				pid = scene.ParamID(paramOff + (uint32(pid) - ch.paramStart))
			}
			it.Kind = scene.PackItemKind(kind, pid, aux)
		}
		if curSpan == 0 && len(sc.Spans) > 0 {
			sc.Spans[0].ItemCount = uint32(len(sc.Items))
		}
		if ch.HasImages {
			sc.SceneFlags |= scene.SceneFlagHasImages
		}
		if ch.DevOn && len(ch.devItemNodes) == len(ch.items) {
			for len(snap.DevItemToNode) < int(itemOff) {
				snap.DevItemToNode = append(snap.DevItemToNode, 0)
			}
			snap.DevItemToNode = append(snap.DevItemToNode, ch.devItemNodes...)
		}
	}
	for i, base := 0, len(sc.Anchors); i < len(ch.anchors); i++ {
		if i == 0 {
			sc.Anchors = append(sc.Anchors, ch.anchors...)
		}
		sc.Anchors[base+i].XFIdx = rXF(sc.Anchors[base+i].XFIdx)
		sc.Anchors[base+i].ClipIdx = rClip(sc.Anchors[base+i].ClipIdx)
	}
	for i, base := 0, len(snap.Hits); i < len(ch.hits); i++ {
		if i == 0 {
			snap.Hits = append(snap.Hits, ch.hits...)
		}
		snap.Hits[base+i].XFIdx = rXF(snap.Hits[base+i].XFIdx)
		snap.Hits[base+i].ClipIdx = rClip(snap.Hits[base+i].ClipIdx)
	}
	for i, base := 0, len(snap.ChannelBinds); i < len(ch.binds); i++ {
		if i == 0 {
			snap.ChannelBinds = append(snap.ChannelBinds, ch.binds...)
		}
		cb := &snap.ChannelBinds[base+i]
		switch cb.TargetKind {
		case TargetParamColor:
			cb.ItemSlot = itemOff + (cb.ItemSlot - ch.itemStart)
			if cb.TargetSlot != 0 && len(ch.params) > 0 {
				cb.TargetSlot = uint32(paramOff + (cb.TargetSlot - ch.paramStart))
			}
			if cb.BaseParamID != 0 && len(ch.params) > 0 {
				cb.BaseParamID = scene.ParamID(paramOff + (uint32(cb.BaseParamID) - ch.paramStart))
			}
		case TargetTransform2D, TargetTransform3D:
			cb.TargetSlot = uint32(rXF(uint16(cb.TargetSlot)))
		case TargetClipRect, TargetClipRadii:
			cb.TargetSlot = uint32(rClip(int32(cb.TargetSlot)))
		case TargetParamScalar:
			if cb.TargetSlot != 0 && len(ch.params) > 0 {
				cb.TargetSlot = uint32(paramOff + (cb.TargetSlot - ch.paramStart))
			}
		}
	}
	snap.AccessNodes = append(snap.AccessNodes, ch.accessNodes...)
	snap.Viewports = append(snap.Viewports, ch.viewports...)
}
