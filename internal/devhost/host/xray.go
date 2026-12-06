package host

import (
	"fmt"
	"image"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/probe/ctl"
)

const (
	xrayRingCap        = 8
	autoJankCooldownNS = int64(250 * time.Millisecond)
)

type xrayCapture struct {
	id      uint64
	tsNS    int64
	summary ctl.FrameCaptureSummary
	plan    scene.FramePlan
}

// xrayStore maintains a bounded ring buffer of deep-copied L0 FramePlan
// snapshots for zero-overhead on-demand inspection in Process A.
// When armed is false, normal frame rendering performs zero allocations or locks.
type xrayStore struct {
	armed          atomic.Bool
	userCleared    atomic.Bool
	lastAutoJankNS atomic.Int64
	mu             sync.RWMutex
	nextID         uint64
	ring           [xrayRingCap]xrayCapture
	head           int
	count          int
}

func newXrayStore() *xrayStore {
	return &xrayStore{}
}

func (x *xrayStore) armCapture() {
	if x == nil {
		return
	}
	x.userCleared.Store(false)
	x.armed.Store(true)
}

func (x *xrayStore) autoCaptureJankOnMain(plan *scene.FramePlan, tsNS int64) bool {
	if x == nil || plan == nil {
		return false
	}
	prev := x.lastAutoJankNS.Load()
	if prev != 0 && tsNS >= prev && tsNS-prev < autoJankCooldownNS {
		return false
	}
	if !x.lastAutoJankNS.CompareAndSwap(prev, tsNS) {
		return false
	}
	x.userCleared.Store(false)
	x.capture(plan, tsNS)
	return true
}

func (x *xrayStore) maybeCaptureOnMain(plan *scene.FramePlan, tsNS int64) bool {
	if x == nil || plan == nil || !x.armed.Load() {
		return false
	}
	if !x.armed.Swap(false) {
		return false
	}
	x.capture(plan, tsNS)
	return true
}

func (x *xrayStore) capture(plan *scene.FramePlan, tsNS int64) ctl.FrameCaptureSummary {
	x.userCleared.Store(false)
	x.mu.Lock()
	defer x.mu.Unlock()

	x.nextID++
	id := x.nextID
	slot := &x.ring[x.head]
	slot.id = id
	slot.tsNS = tsNS
	deepCopyFramePlan(&slot.plan, plan)
	slot.summary = buildFrameCaptureSummary(id, tsNS, &slot.plan)

	x.head = (x.head + 1) % xrayRingCap
	if x.count < xrayRingCap {
		x.count++
	}
	return cloneFrameCaptureSummary(slot.summary)
}

func (x *xrayStore) last() (ctl.FrameCaptureSummary, bool) {
	if x == nil {
		return ctl.FrameCaptureSummary{}, false
	}
	x.mu.RLock()
	defer x.mu.RUnlock()
	if x.count == 0 {
		return ctl.FrameCaptureSummary{}, false
	}
	idx := (x.head - 1 + xrayRingCap) % xrayRingCap
	return cloneFrameCaptureSummary(x.ring[idx].summary), true
}

func (x *xrayStore) list() []ctl.FrameCaptureSummary {
	if x == nil {
		return []ctl.FrameCaptureSummary{}
	}
	x.mu.RLock()
	defer x.mu.RUnlock()
	out := make([]ctl.FrameCaptureSummary, 0, x.count)
	start := (x.head - x.count + xrayRingCap) % xrayRingCap
	for i := 0; i < x.count; i++ {
		idx := (start + i) % xrayRingCap
		out = append(out, cloneFrameCaptureSummary(x.ring[idx].summary))
	}
	return out
}

func (x *xrayStore) clear() {
	if x == nil {
		return
	}
	x.armed.Store(false)
	x.userCleared.Store(true)
	x.mu.Lock()
	x.head = 0
	x.count = 0
	x.ring = [xrayRingCap]xrayCapture{}
	x.mu.Unlock()
}

func (x *xrayStore) snapshotLatestPlan(dst *scene.FramePlan) bool {
	return x.snapshotPlanByID(0, dst)
}

func (x *xrayStore) findIndexLocked(id uint64) (int, bool) {
	if x.count == 0 {
		return -1, false
	}
	if id == 0 {
		return (x.head - 1 + xrayRingCap) % xrayRingCap, true
	}
	start := (x.head - x.count + xrayRingCap) % xrayRingCap
	for i := 0; i < x.count; i++ {
		idx := (start + i) % xrayRingCap
		if x.ring[idx].id == id {
			return idx, true
		}
	}
	return -1, false
}

func (x *xrayStore) snapshotPlanByID(id uint64, dst *scene.FramePlan) bool {
	if x == nil || dst == nil {
		return false
	}
	x.mu.RLock()
	defer x.mu.RUnlock()
	idx, ok := x.findIndexLocked(id)
	if !ok {
		return false
	}
	deepCopyFramePlan(dst, &x.ring[idx].plan)
	return true
}

func (x *xrayStore) dumpByID(id uint64) (ctl.FrameCaptureDump, bool) {
	if x == nil {
		return ctl.FrameCaptureDump{}, false
	}
	x.mu.RLock()
	idx, ok := x.findIndexLocked(id)
	if !ok {
		x.mu.RUnlock()
		return ctl.FrameCaptureDump{}, false
	}
	sum := cloneFrameCaptureSummary(x.ring[idx].summary)
	var planCopy scene.FramePlan
	deepCopyFramePlan(&planCopy, &x.ring[idx].plan)
	x.mu.RUnlock()

	return ctl.FrameCaptureDump{
		Summary:     sum,
		Primitives:  extractPlanPrimitives(&planCopy),
		Layers:      sum.Layers,
		Batches:     sum.Batches,
		DamageRects: sum.DamageRects,
	}, true
}

func cloneFrameCaptureSummary(s ctl.FrameCaptureSummary) ctl.FrameCaptureSummary {
	if len(s.DamageRects) > 0 {
		s.DamageRects = append([]ctl.Rect(nil), s.DamageRects...)
	}
	if len(s.Layers) > 0 {
		s.Layers = append([]ctl.LayerSummary(nil), s.Layers...)
	}
	if len(s.Batches) > 0 {
		s.Batches = append([]ctl.BatchSummary(nil), s.Batches...)
	}
	return s
}

func deepCopyFramePlan(dst, src *scene.FramePlan) {
	if dst == nil || src == nil {
		return
	}
	dst.Viewport = src.Viewport
	dst.Scale = src.Scale
	dst.BufferAge = src.BufferAge
	dst.LayersVersion = src.LayersVersion
	dst.LayersResolveSeq = src.LayersResolveSeq
	dst.LayerOrderSeq = src.LayerOrderSeq
	dst.Flags = src.Flags

	dst.Primitives = append(dst.Primitives[:0], src.Primitives...)
	dst.Layers = append(dst.Layers[:0], src.Layers...)
	dst.LayerPaintRank = append(dst.LayerPaintRank[:0], src.LayerPaintRank...)
	dst.Clips = append(dst.Clips[:0], src.Clips...)
	dst.Params = append(dst.Params[:0], src.Params...)
	dst.Brushes = append(dst.Brushes[:0], src.Brushes...)
	dst.GradientStops = append(dst.GradientStops[:0], src.GradientStops...)

	dst.CurveShapes = append(dst.CurveShapes[:0], src.CurveShapes...)
	dst.CurveSegs = append(dst.CurveSegs[:0], src.CurveSegs...)
	dst.CurveBands = append(dst.CurveBands[:0], src.CurveBands...)
	dst.CurveIndices = append(dst.CurveIndices[:0], src.CurveIndices...)
	dst.CurvesDirty = src.CurvesDirty

	dst.SlabDirty = append(dst.SlabDirty[:0], src.SlabDirty...)
	dst.ParamDirty = append(dst.ParamDirty[:0], src.ParamDirty...)
	dst.BrushDirty = append(dst.BrushDirty[:0], src.BrushDirty...)
	dst.LayerDirty = append(dst.LayerDirty[:0], src.LayerDirty...)
	dst.LayersDirty = src.LayersDirty
	dst.ClipsDirty = src.ClipsDirty
	dst.StopsDirty = src.StopsDirty
	dst.SlabReallocated = src.SlabReallocated

	dst.Batches = append(dst.Batches[:0], src.Batches...)
	dst.BatchBounds = append(dst.BatchBounds[:0], src.BatchBounds...)
	dst.EarlyZBatches = append(dst.EarlyZBatches[:0], src.EarlyZBatches...)
	dst.EarlyZBatchBounds = append(dst.EarlyZBatchBounds[:0], src.EarlyZBatchBounds...)
	dst.EarlyZOrders = append(dst.EarlyZOrders[:0], src.EarlyZOrders...)
	dst.EarlyZTotalPrims = src.EarlyZTotalPrims

	dst.IndirectGroups = append(dst.IndirectGroups[:0], src.IndirectGroups...)
	dst.PrimIndices = append(dst.PrimIndices[:0], src.PrimIndices...)
	dst.PrimDepths = append(dst.PrimDepths[:0], src.PrimDepths...)
	dst.IndirectDirty = src.IndirectDirty

	dst.Transforms3D = append(dst.Transforms3D[:0], src.Transforms3D...)
	dst.Transforms3DDirty = src.Transforms3DDirty

	dst.Passes = append(dst.Passes[:0], src.Passes...)
	dst.PassOps = append(dst.PassOps[:0], src.PassOps...)
	dst.CachedLayers = append(dst.CachedLayers[:0], src.CachedLayers...)
	dst.CompositorLayers = append(dst.CompositorLayers[:0], src.CompositorLayers...)

	dst.DamageRects = append(dst.DamageRects[:0], src.DamageRects...)
	dst.DamageUnion = src.DamageUnion
	dst.FullDamage = src.FullDamage
	dst.Stats = src.Stats
}

func buildFrameCaptureSummary(id uint64, tsNS int64, p *scene.FramePlan) ctl.FrameCaptureSummary {
	sum := ctl.FrameCaptureSummary{
		CaptureID:   id,
		TimestampNS: tsNS,
	}
	if p == nil {
		return sum
	}
	sum.Viewport = [2]int{p.Viewport.Dx(), p.Viewport.Dy()}
	sum.Scale = p.Scale
	sum.BatchCount = len(p.Batches)
	sum.LayerCount = len(p.Layers)
	batchPrimTotal := 0
	for _, b := range p.Batches {
		batchPrimTotal += int(b.Range.Count)
	}
	switch {
	case p.Stats.LivePrimitives > 0:
		sum.PrimCount = p.Stats.LivePrimitives
	case len(p.Batches) > 0:
		sum.PrimCount = batchPrimTotal
	default:
		sum.PrimCount = len(p.Primitives)
	}
	sum.EarlyZPrims = int(p.EarlyZTotalPrims)
	if sum.EarlyZPrims == 0 && len(p.EarlyZBatches) > 0 {
		for _, eb := range p.EarlyZBatches {
			sum.EarlyZPrims += int(eb.Range.Count)
		}
	}
	sum.EarlyZActive = p.Flags&scene.PlanHasOpaqueEarlyZ != 0
	sum.IndirectGroups = len(p.IndirectGroups)
	sum.IndirectActive = p.Flags&scene.PlanHasIndirect != 0 && sum.IndirectGroups > 0
	if !sum.IndirectActive {
		sum.IndirectSkipReason = indirectSkipReason(p)
	}

	if len(p.DamageRects) > 0 {
		sum.DamageRects = make([]ctl.Rect, 0, len(p.DamageRects))
		for _, r := range p.DamageRects {
			sum.DamageRects = append(sum.DamageRects, rectToCtlRect(r))
		}
	}

	if len(p.Layers) > 0 {
		primCounts := make([]int, len(p.Layers))
		if len(p.Batches) > 0 {
			for _, b := range p.Batches {
				start := int(b.Range.Start)
				end := min(start+int(b.Range.Count), len(p.Primitives))
				for idx := max(start, 0); idx < end; idx++ {
					lid := int(p.Primitives[idx].LayerID)
					if lid >= 0 && lid < len(primCounts) {
						primCounts[lid]++
					}
				}
			}
		} else {
			for i := range p.Primitives {
				lid := int(p.Primitives[i].LayerID)
				if lid >= 0 && lid < len(primCounts) {
					primCounts[lid]++
				}
			}
		}
		sum.Layers = make([]ctl.LayerSummary, len(p.Layers))
		for i, lg := range p.Layers {
			sum.Layers[i] = ctl.LayerSummary{
				ID:        uint32(i),
				Parent:    0,
				Opacity:   lg.Opacity,
				Clip:      clipTierName(lg.ClipTier()),
				PrimCount: primCounts[i],
				Visible:   lg.Visible(),
			}
		}
	}

	if len(p.Batches) > 0 {
		batchBlends := resolveBatchBlends(p)
		sum.Batches = make([]ctl.BatchSummary, len(p.Batches))
		for i, b := range p.Batches {
			reason := "initial"
			if i > 0 {
				reason = batchBreakReason(p.Batches[i-1], b, batchBlends[i-1], batchBlends[i])
			}
			sum.Batches[i] = ctl.BatchSummary{
				Index:       i,
				Kind:        shaderClassName(b.Shader),
				LayerID:     uint32(b.LayerID),
				PrimCount:   int(b.Range.Count),
				BreakReason: reason,
			}
		}
	}
	return sum
}

func resolveBatchBlends(p *scene.FramePlan) []scene.BlendMode {
	blends := make([]scene.BlendMode, len(p.Batches))
	for i := range p.Passes {
		pn := p.Passes[i]
		for _, op := range pn.Ops(p) {
			if op.Kind != scene.OpDrawBatches {
				continue
			}
			mode := pn.Blend
			if op.Blend != scene.BlendNormal {
				mode = op.Blend
			}
			start := int(op.BatchStart)
			end := min(start+int(op.BatchCount), len(blends))
			for bi := max(start, 0); bi < end; bi++ {
				blends[bi] = mode
			}
		}
	}
	return blends
}

func indirectSkipReason(p *scene.FramePlan) string {
	if p.Flags&scene.PlanHasPasses != 0 || len(p.Passes) > 0 {
		return "passes_active"
	}
	src := p.Batches
	if p.Flags&scene.PlanHasOpaqueEarlyZ != 0 && len(p.EarlyZBatches) > 0 && p.EarlyZTotalPrims > 0 {
		src = p.EarlyZBatches
	}
	if len(src) < 16 {
		return "too_few_batches"
	}
	for _, b := range src {
		if b.Range.Count == 0 {
			continue
		}
		if b.Shader == scene.ShaderBackdropBlur || b.Shader == scene.ShaderClipMask ||
			b.Shader == scene.ShaderGlyphSubpixel || b.Clip == scene.ClipStencil ||
			b.Flags&scene.BatchFlag3D != 0 ||
			((b.Shader == scene.ShaderImage || b.Shader == scene.ShaderGlyphMask || b.Shader == scene.ShaderGlyphColor) && b.AtlasPage >= 64) {
			return "unsupported_shader_or_clip"
		}
	}
	return "insufficient_reduction"
}

func batchBreakReason(prev, cur scene.DrawBatch, prevBlend, curBlend scene.BlendMode) string {
	if curBlend != prevBlend {
		return "blend_change"
	}
	if cur.Clip != prev.Clip {
		return "clip_change"
	}
	if cur.Shader != prev.Shader {
		return "kind_change"
	}
	if cur.AtlasKind != prev.AtlasKind {
		return "atlas_kind_change"
	}
	if cur.AtlasPage != prev.AtlasPage {
		return "atlas_page_change"
	}
	if cur.LayerID != prev.LayerID {
		return "layer_change"
	}
	if (cur.Flags &^ scene.BatchFlagUnbounded) != (prev.Flags &^ scene.BatchFlagUnbounded) {
		return "flags_change"
	}
	if cur.Range.Start != prev.Range.Start+prev.Range.Count {
		return "slab_non_contiguous"
	}
	return "order_change"
}

func rectToCtlRect(r image.Rectangle) ctl.Rect {
	return ctl.Rect{
		X: float32(r.Min.X),
		Y: float32(r.Min.Y),
		W: float32(r.Dx()),
		H: float32(r.Dy()),
	}
}

func clipTierName(t scene.ClipTier) string {
	switch t {
	case scene.ClipScissor:
		return "scissor"
	case scene.ClipRoundedSDF:
		return "rounded_sdf"
	case scene.ClipStencil:
		return "stencil"
	case scene.ClipA8Mask:
		return "a8_mask"
	default:
		return ""
	}
}

func shaderClassName(s scene.ShaderClass) string {
	switch s {
	case scene.ShaderSDF:
		return "sdf"
	case scene.ShaderSDFRich:
		return "sdf_rich"
	case scene.ShaderGlyphMask:
		return "glyph_mask"
	case scene.ShaderGlyphColor:
		return "glyph_color"
	case scene.ShaderGlyphSubpixel:
		return "glyph_subpixel"
	case scene.ShaderImage:
		return "image"
	case scene.ShaderBackdropBlur:
		return "backdrop_blur"
	case scene.ShaderClipMask:
		return "clip_mask"
	case scene.ShaderCurve:
		return "curve"
	case scene.ShaderCustom:
		return "custom"
	default:
		return fmt.Sprintf("shader_%d", s)
	}
}

func primKindName(k scene.PrimitiveKind) string {
	switch k {
	case scene.PrimRect:
		return "rect"
	case scene.PrimGlyph:
		return "glyph"
	case scene.PrimImage:
		return "image"
	case scene.PrimShadow:
		return "shadow"
	case scene.PrimBackdropBlur:
		return "backdrop_blur"
	case scene.PrimClipMask:
		return "clip_mask"
	case scene.PrimDecoration:
		return "decoration"
	case scene.PrimCurve:
		return "curve"
	case scene.PrimCustom:
		return "custom"
	default:
		return fmt.Sprintf("prim_%d", k)
	}
}

func buildEarlyZSet(p *scene.FramePlan) map[uint32]bool {
	if p == nil || len(p.EarlyZBatches) == 0 {
		return nil
	}
	earlyZSet := make(map[uint32]bool, len(p.EarlyZBatches)*4)
	for _, eb := range p.EarlyZBatches {
		end := min(eb.Range.Start+eb.Range.Count, uint32(len(p.Primitives)))
		for idx := eb.Range.Start; idx < end; idx++ {
			earlyZSet[idx] = true
		}
	}
	return earlyZSet
}

func extractPlanPrimitives(p *scene.FramePlan) []ctl.PixelPrimHit {
	if p == nil || len(p.Primitives) == 0 {
		return []ctl.PixelPrimHit{}
	}
	earlyZSet := buildEarlyZSet(p)
	out := make([]ctl.PixelPrimHit, 0, min(len(p.Primitives), 4096))
	visit := func(idx int) {
		if idx < 0 || idx >= len(p.Primitives) {
			return
		}
		pr := p.Primitives[idx]
		layer := scene.LayerGPU{
			Transform: scene.IdentityTransform(),
			Opacity:   1,
			Flags:     scene.LayerGPUFlagVisible,
		}
		if int(pr.LayerID) < len(p.Layers) {
			layer = p.Layers[pr.LayerID]
		}
		lb := pr.LocalBounds()
		wb := scene.TransformRect(layer.Transform, lb)
		out = append(out, ctl.PixelPrimHit{
			Index:   idx,
			Kind:    primKindName(pr.Kind),
			LayerID: uint32(pr.LayerID),
			Bounds: ctl.Rect{
				X: float32(wb.X),
				Y: float32(wb.Y),
				W: float32(wb.W),
				H: float32(wb.H),
			},
			Opacity:  layer.Opacity,
			EarlyZ:   earlyZSet[uint32(idx)],
			Clipped:  layer.ClipTier() != scene.ClipNone || layer.HasClipChain(),
			ColorHex: primColorHex(pr, p),
		})
	}
	if len(p.Batches) > 0 {
		for _, b := range p.Batches {
			start := int(b.Range.Start)
			end := min(start+int(b.Range.Count), len(p.Primitives))
			for idx := max(start, 0); idx < end; idx++ {
				visit(idx)
			}
		}
	} else {
		for idx := range p.Primitives {
			visit(idx)
		}
	}
	return out
}

func explainPixel(x, y int, p *scene.FramePlan, pix []byte, stride, w, h int, scale float32) ctl.ExplainPixelResult {
	if scale <= 0 {
		if p != nil && p.Scale > 0 {
			scale = p.Scale
		} else {
			scale = 1
		}
	}

	var rgba [4]uint8
	px := int(math.Round(float64(x) * float64(scale)))
	py := int(math.Round(float64(y) * float64(scale)))
	if len(pix) > 0 && stride >= 4 && px >= 0 && px < w && py >= 0 && py < h {
		off := py*stride + px*4
		if off >= 0 && off+4 <= len(pix) {
			rgba = [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
		}
	}

	res := ctl.ExplainPixelResult{
		X:          x,
		Y:          y,
		RGBA:       rgba,
		Hex:        formatRGBAHex(rgba),
		Primitives: []ctl.PixelPrimHit{},
	}
	if p == nil || len(p.Primitives) == 0 {
		return res
	}

	fx := float64(x)
	fy := float64(y)

	earlyZSet := buildEarlyZSet(p)

	visitPrim := func(idx int) {
		if idx < 0 || idx >= len(p.Primitives) {
			return
		}
		pr := p.Primitives[idx]
		layer := scene.LayerGPU{
			Transform: scene.IdentityTransform(),
			Opacity:   1,
			Flags:     scene.LayerGPUFlagVisible,
		}
		if int(pr.LayerID) < len(p.Layers) {
			layer = p.Layers[pr.LayerID]
		}
		if !layer.Visible() || layer.Opacity <= 0 {
			return
		}
		lb := pr.LocalBounds()
		if lb.W <= 0 || lb.H <= 0 {
			return
		}
		wb := scene.TransformRect(layer.Transform, lb)
		if wb.W <= 0 || wb.H <= 0 {
			return
		}
		if fx < wb.X || fx >= wb.X+wb.W || fy < wb.Y || fy >= wb.Y+wb.H {
			return
		}

		res.Primitives = append(res.Primitives, ctl.PixelPrimHit{
			Index:   idx,
			Kind:    primKindName(pr.Kind),
			LayerID: uint32(pr.LayerID),
			Bounds: ctl.Rect{
				X: float32(wb.X),
				Y: float32(wb.Y),
				W: float32(wb.W),
				H: float32(wb.H),
			},
			Opacity:  layer.Opacity,
			EarlyZ:   earlyZSet[uint32(idx)],
			Clipped:  isPointClipped(fx, fy, layer, p.Clips),
			ColorHex: primColorHex(pr, p),
		})
	}

	if len(p.Batches) > 0 {
		for _, b := range p.Batches {
			start := int(b.Range.Start)
			end := min(start+int(b.Range.Count), len(p.Primitives))
			for idx := max(start, 0); idx < end; idx++ {
				visitPrim(idx)
			}
		}
	} else {
		for idx := range p.Primitives {
			visitPrim(idx)
		}
	}

	return res
}

func isPointClipped(x, y float64, layer scene.LayerGPU, clips []scene.ClipNodeGPU) bool {
	if layer.ClipTier() != scene.ClipNone && layer.ClipBounds[2] > 0 && layer.ClipBounds[3] > 0 {
		cx, cy := float64(layer.ClipBounds[0]), float64(layer.ClipBounds[1])
		cw, ch := float64(layer.ClipBounds[2]), float64(layer.ClipBounds[3])
		if x < cx || x >= cx+cw || y < cy || y >= cy+ch {
			return true
		}
	}
	if layer.HasClipChain() && len(clips) > 0 {
		idx := layer.ClipAux
		for step := 0; step < 8 && idx != scene.ClipNodeNone && int(idx) < len(clips); step++ {
			cn := clips[idx]
			if cn.Bounds[2] > 0 && cn.Bounds[3] > 0 {
				lx := float64(cn.InvXform[0])*x + float64(cn.InvXform[2])*y + float64(cn.InvXform[4])
				ly := float64(cn.InvXform[1])*x + float64(cn.InvXform[3])*y + float64(cn.InvXform[5])
				bx, by := float64(cn.Bounds[0]), float64(cn.Bounds[1])
				bw, bh := float64(cn.Bounds[2]), float64(cn.Bounds[3])
				if lx < bx || lx >= bx+bw || ly < by || ly >= by+bh {
					return true
				}
			}
			idx = cn.ParentIndex
		}
	}
	return false
}

func primColorHex(pr scene.Primitive, p *scene.FramePlan) string {
	switch {
	case pr.Flags&scene.PrimFlagInlineColor != 0:
		c := pr.InlineColor
		return formatRGBAHex([4]uint8{
			uint8(c),
			uint8(c >> 8),
			uint8(c >> 16),
			uint8(c >> 24),
		})
	case pr.ParamID != 0 && int(pr.ParamID) < len(p.Params):
		return formatFloatRGBAHex(p.Params[pr.ParamID].Color)
	case pr.Flags&scene.PrimFlagGradient != 0 && pr.AuxID != 0 && int(pr.AuxID) < len(p.Brushes):
		return formatFloatRGBAHex(p.Brushes[pr.AuxID].Color0)
	default:
		return ""
	}
}

func formatFloatRGBAHex(c [4]float32) string {
	return formatRGBAHex([4]uint8{
		floatToU8(c[0]),
		floatToU8(c[1]),
		floatToU8(c[2]),
		floatToU8(c[3]),
	})
}

func floatToU8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(float64(v) * 255))
}

func formatRGBAHex(rgba [4]uint8) string {
	return fmt.Sprintf("#%02X%02X%02X%02X", rgba[0], rgba[1], rgba[2], rgba[3])
}
