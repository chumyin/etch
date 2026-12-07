package gpu

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"math"
	"slices"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/scene"
)

const streamMagic = "ETCHFRM1"
const streamVersion uint32 = 1

const (
	streamFlagFull uint32 = 1 << iota
	streamFlagFullDamage
	streamFlagCurvesDirty
	streamFlagLayersDirty
	streamFlagClipsDirty
	streamFlagStopsDirty
	streamFlagSlabRealloc
	streamFlagIndirectDirty
	streamFlagTransforms3DDirty
	streamFlagCustomBindingsFull
)

// Section presence mask in encoded frame header.
const (
	secPrimsFull uint32 = 1 << iota
	secPrimsDelta
	secLayersFull
	secLayersDelta
	secLayerRankFull
	secClipsFull
	secParamsFull
	secParamsDelta
	secBrushesFull
	secBrushesDelta
	secStopsFull
	secCurvesFull
	secTransforms3DFull
	secBatchesFull
	secBatchBoundsFull
	secEarlyZBatchesFull
	secEarlyZBoundsFull
	secEarlyZOrdersFull
	secIndirectGroupsFull
	secPrimIndicesFull
	secPrimDepthsFull
	secPassesFull
	secPassOpsFull
	secCachedLayersFull
	secCompLayersFull
	secSlabDirty
	secParamDirty
	secBrushDirty
	secLayerDirty
	secDamageRects
	secAtlasOps
	secImageOps
)

const (
	atlasOpEnsure  byte = 1
	atlasOpUpload  byte = 2
	atlasOpRelease byte = 3

	imageOpPut byte = 1
	imageOpDel byte = 2
)

var (
	// ErrInvalidFrameStream indicates a truncated, corrupt, or incompatible frame packet.
	ErrInvalidFrameStream = errors.New("gpu: invalid frame stream packet")
)

// TapRenderer wraps a Renderer and forwards successfully rendered frames to onFrame.
type TapRenderer struct {
	inner   Renderer
	onFrame func(plan *scene.FramePlan, res Resources, stats FrameStats)
}

// NewTapRenderer wraps inner and invokes onFrame after each successful Render call.
func NewTapRenderer(inner Renderer, onFrame func(plan *scene.FramePlan, res Resources, stats FrameStats)) *TapRenderer {
	return &TapRenderer{inner: inner, onFrame: onFrame}
}

func (t *TapRenderer) Caps() Caps {
	if t == nil || t.inner == nil {
		return Caps{}
	}
	return t.inner.Caps()
}

func (t *TapRenderer) BufferAge() int {
	if t == nil || t.inner == nil {
		return 0
	}
	return t.inner.BufferAge()
}

func (t *TapRenderer) Render(plan *scene.FramePlan, res Resources) (FrameStats, error) {
	if t == nil || t.inner == nil {
		return FrameStats{}, nil
	}
	stats, err := t.inner.Render(plan, res)
	if err == nil && t.onFrame != nil {
		t.onFrame(plan, res, stats)
	}
	return stats, err
}

func (t *TapRenderer) Present() error {
	if t == nil || t.inner == nil {
		return nil
	}
	return t.inner.Present()
}

func (t *TapRenderer) Resize(width, height int, scale float32) error {
	if t == nil || t.inner == nil {
		return nil
	}
	return t.inner.Resize(width, height, scale)
}

func (t *TapRenderer) SetResidency(tier ResidencyTier) {
	if t != nil && t.inner != nil {
		t.inner.SetResidency(tier)
	}
}

func (t *TapRenderer) Destroy() {
	if t != nil && t.inner != nil {
		t.inner.Destroy()
	}
}

// Ready implements FrameWaiter when the underlying Renderer supports it.
func (t *TapRenderer) Ready(wake func()) bool {
	if t != nil && t.inner != nil {
		if fw, ok := t.inner.(FrameWaiter); ok {
			return fw.Ready(wake)
		}
	}
	return true
}

// ResetSession implements SessionResetter when the underlying Renderer supports it.
func (t *TapRenderer) ResetSession() {
	if t != nil && t.inner != nil {
		if sr, ok := t.inner.(SessionResetter); ok {
			sr.ResetSession()
		}
	}
}

// RenderOverlay implements OverlayRenderer when the underlying Renderer supports it.
func (t *TapRenderer) RenderOverlay(plan *scene.FramePlan, res Resources) (FrameStats, error) {
	if t != nil && t.inner != nil {
		if ov, ok := t.inner.(OverlayRenderer); ok {
			return ov.RenderOverlay(plan, res)
		}
	}
	return FrameStats{}, nil
}

// Readback implements ReadbackRenderer when the underlying Renderer supports it.
func (t *TapRenderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if t != nil && t.inner != nil {
		if rr, ok := t.inner.(ReadbackRenderer); ok {
			return rr.Readback(dst)
		}
	}
	return 0, 0, 0, false
}

// ExportOffscreenTexture implements OffscreenTargetExporter when the underlying Renderer supports it.
func (t *TapRenderer) ExportOffscreenTexture() (ExternalTextureDesc, bool) {
	if t != nil && t.inner != nil {
		if ex, ok := t.inner.(OffscreenTargetExporter); ok {
			return ex.ExportOffscreenTexture()
		}
	}
	return ExternalTextureDesc{}, false
}

// ExportPassTexture implements ExportPassReader when the underlying Renderer supports it.
func (t *TapRenderer) ExportPassTexture(exportID uint16) (ExternalTextureDesc, bool) {
	if t != nil && t.inner != nil {
		if ex, ok := t.inner.(ExportPassReader); ok {
			return ex.ExportPassTexture(exportID)
		}
	}
	return ExternalTextureDesc{}, false
}

// ReadbackExportPass implements ExportPassReader when the underlying Renderer supports it.
func (t *TapRenderer) ReadbackExportPass(exportID uint16, dst []byte) (stride, width, height int, ok bool) {
	if t != nil && t.inner != nil {
		if ex, ok := t.inner.(ExportPassReader); ok {
			return ex.ReadbackExportPass(exportID, dst)
		}
	}
	return 0, 0, 0, false
}

// StreamWriter incrementally encodes scene.FramePlan and Resources (PagedAtlases
// + ImageCache) deltas into a self-contained binary frame stream.
type StreamWriter struct {
	hasPrev        bool
	prevPrimLen    int
	prevParamLen   int
	prevBrushLen   int
	prevLayerLen   int
	prevCurvesZero bool

	prevLayerRank   []byte
	prevClips       []byte
	prevStops       []byte
	prevTransforms  []byte
	prevBatches     []byte
	prevBatchB      []byte
	prevEZBatches   []byte
	prevEZBounds    []byte
	prevEZOrders    []byte
	prevIndGroups   []byte
	prevPrimIdx     []byte
	prevPrimDepth   []byte
	prevPasses      []byte
	prevPassOps     []byte
	prevCached      []byte
	prevCompLayers  []byte
	prevCustomBinds []byte
	prevCurveShapes []byte
	prevCurveSegs   []byte
	prevCurveBands  []byte
	prevCurveIdx    []byte

	atlasSync AtlasSync
	atlasUp   streamAtlasRecorder

	lastWriteEpoch uint64
	lastEvictEpoch uint64
	seenImages     map[uint16]uint64
	liveImageIDs   []uint16
	delImageIDs    []uint16
	tmpBuf         []byte
}

// Reset clears incremental encoder history so the next frame is encoded in full.
func (w *StreamWriter) Reset() {
	w.hasPrev = false
	w.atlasSync.Reset()
	w.lastWriteEpoch = 0
	w.lastEvictEpoch = 0
	clear(w.seenImages)
}

// ResetAtlases resets atlas delta tracking (e.g., on receiver reconnect).
func (w *StreamWriter) ResetAtlases() {
	w.atlasSync.Reset()
}

// ResetImages clears cached ImageCache generation history.
func (w *StreamWriter) ResetImages() {
	w.lastWriteEpoch = 0
	w.lastEvictEpoch = 0
	clear(w.seenImages)
}

type streamAtlasRecorder struct {
	opCount  uint32
	pageGens [3][atlas.MaxPages]uint64
	buf      []byte
}

func (r *streamAtlasRecorder) reset() {
	r.opCount = 0
	r.buf = r.buf[:0]
}

func (r *streamAtlasRecorder) EnsurePage(kind scene.AtlasKind, page atlas.PageID, width, height, bpp int, gen uint64) {
	if int(kind) < len(r.pageGens) && int(page) < atlas.MaxPages {
		r.pageGens[kind][page] = gen
	}
	r.opCount++
	r.buf = append(r.buf, atlasOpEnsure, byte(kind))
	r.buf = binary.LittleEndian.AppendUint16(r.buf, uint16(page))
	r.buf = binary.LittleEndian.AppendUint32(r.buf, uint32(width))
	r.buf = binary.LittleEndian.AppendUint32(r.buf, uint32(height))
	r.buf = binary.LittleEndian.AppendUint32(r.buf, uint32(bpp))
	r.buf = binary.LittleEndian.AppendUint64(r.buf, gen)
}

func (r *streamAtlasRecorder) UploadRect(kind scene.AtlasKind, page atlas.PageID, rect image.Rectangle, pix []byte, stride int) {
	if rect.Empty() {
		return
	}
	bpp := 1
	if kind == scene.AtlasColor {
		bpp = 4
	}
	rowBytes := rect.Dx() * bpp
	need := rowBytes * rect.Dy()
	if stride <= 0 {
		stride = rowBytes
	}
	if stride < rowBytes || len(pix) < (rect.Dy()-1)*stride+rowBytes {
		return
	}
	var gen uint64
	if int(kind) < len(r.pageGens) && int(page) < atlas.MaxPages {
		gen = r.pageGens[kind][page]
	}
	r.opCount++
	r.buf = append(r.buf, atlasOpUpload, byte(kind))
	r.buf = binary.LittleEndian.AppendUint16(r.buf, uint16(page))
	r.buf = binary.LittleEndian.AppendUint64(r.buf, gen)
	r.buf = appendRect(r.buf, rect)
	r.buf = binary.LittleEndian.AppendUint32(r.buf, uint32(need))
	if stride == rowBytes {
		r.buf = append(r.buf, pix[:need]...)
		return
	}
	start := len(r.buf)
	r.buf = slices.Grow(r.buf, need)
	r.buf = r.buf[:start+need]
	dst := r.buf[start:]
	for y := 0; y < rect.Dy(); y++ {
		copy(dst[y*rowBytes:(y+1)*rowBytes], pix[y*stride:y*stride+rowBytes])
	}
}

func (r *streamAtlasRecorder) ReleasePage(kind scene.AtlasKind, page atlas.PageID) {
	if int(kind) < len(r.pageGens) && int(page) < atlas.MaxPages {
		r.pageGens[kind][page] = 0
	}
	r.opCount++
	r.buf = append(r.buf, atlasOpRelease, byte(kind))
	r.buf = binary.LittleEndian.AppendUint16(r.buf, uint16(page))
}

func appendRect(dst []byte, r image.Rectangle) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(r.Min.X)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(r.Min.Y)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(r.Max.X)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(r.Max.Y)))
	return dst
}

func podSliceBytes[T any](s []T) []byte {
	if len(s) == 0 {
		return nil
	}
	var zero T
	elem := int(unsafe.Sizeof(zero))
	return unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), len(s)*elem)
}

func appendPODSlice[T any](dst []byte, s []T) []byte {
	var zero T
	elem := uint32(unsafe.Sizeof(zero))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(s)))
	dst = binary.LittleEndian.AppendUint32(dst, elem)
	if len(s) > 0 {
		dst = append(dst, podSliceBytes(s)...)
	}
	return dst
}

func appendPODSliceIfChanged[T any](dst []byte, s []T, prev *[]byte, force bool) (out []byte, wrote bool) {
	raw := podSliceBytes(s)
	if !force && bytes.Equal(raw, *prev) {
		return dst, false
	}
	*prev = append((*prev)[:0], raw...)
	return appendPODSlice(dst, s), true
}

func appendSlabRanges[T any](dst []byte, s []T, ranges []scene.SlabRange) []byte {
	var zero T
	elem := uint32(unsafe.Sizeof(zero))
	dst = binary.LittleEndian.AppendUint32(dst, elem)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(ranges)))
	for _, r := range ranges {
		dst = appendSingleSpan(dst, s, r.Start, r.Count)
	}
	return dst
}

func appendParamRanges[T any](dst []byte, s []T, ranges []scene.ParamRange) []byte {
	var zero T
	elem := uint32(unsafe.Sizeof(zero))
	dst = binary.LittleEndian.AppendUint32(dst, elem)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(ranges)))
	for _, r := range ranges {
		dst = appendSingleSpan(dst, s, r.Start, r.Count)
	}
	return dst
}

func appendSingleSpan[T any](dst []byte, s []T, start, count uint32) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, start)
	dst = binary.LittleEndian.AppendUint32(dst, count)
	if count == 0 {
		return dst
	}
	end := int(start) + int(count)
	if int(start) < 0 || end > len(s) {
		return dst
	}
	return append(dst, podSliceBytes(s[start:end])...)
}

func appendPassEffectBytes(dst []byte, cf [3]float32, hasCF bool, mat uint16, pad float32, tint uint32, u0, u1, u2 [4]float32, tex [3]uint16, nearest bool) []byte {
	for _, f := range cf {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(f))
	}
	dst = append(dst, boolByte(hasCF), boolByte(nearest))
	dst = binary.LittleEndian.AppendUint16(dst, mat)
	dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(pad))
	dst = binary.LittleEndian.AppendUint32(dst, tint)
	for _, vec := range [3][4]float32{u0, u1, u2} {
		for _, f := range vec {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(f))
		}
	}
	for _, tid := range tex {
		dst = binary.LittleEndian.AppendUint16(dst, tid)
	}
	return dst
}

func encodePasses(dst []byte, passes []scene.PassNode) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(passes)))
	for i := range passes {
		p := &passes[i]
		dst = append(dst, byte(p.Kind), byte(p.Blend), byte(p.MaskMode), boolByte(p.NeedsDstCopy))
		dst = binary.LittleEndian.AppendUint16(dst, uint16(p.LayerID))
		dst = binary.LittleEndian.AppendUint16(dst, p.ParentPass)
		dst = binary.LittleEndian.AppendUint16(dst, p.MaskPass)
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(p.Opacity))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(p.BlurRadius))
		dst = binary.LittleEndian.AppendUint32(dst, p.OpStart)
		dst = binary.LittleEndian.AppendUint32(dst, p.OpCount)
		dst = binary.LittleEndian.AppendUint32(dst, p.EarlyZTotalPrims)
		dst = binary.LittleEndian.AppendUint16(dst, p.ExportID)
		dst = append(dst, boolByte(p.ExportOnly))
		dst = appendRect(dst, p.BoundsPx)
		dst = appendPassEffectBytes(dst, p.ColorFilter, p.HasColorFilter, p.EffectMaterial, p.EffectPad, p.EffectTint, p.EffectU0, p.EffectU1, p.EffectU2, p.EffectTex, p.EffectFilterNearest)
	}
	return dst
}

func encodePassOps(dst []byte, ops []scene.PassOp) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(ops)))
	for i := range ops {
		op := &ops[i]
		dst = append(dst, byte(op.Kind), byte(op.Blend), byte(op.MaskMode), 0)
		dst = binary.LittleEndian.AppendUint16(dst, op.PassIndex)
		dst = binary.LittleEndian.AppendUint16(dst, op.MaskPass)
		dst = binary.LittleEndian.AppendUint32(dst, op.BatchStart)
		dst = binary.LittleEndian.AppendUint32(dst, op.BatchCount)
		dst = binary.LittleEndian.AppendUint32(dst, op.EarlyZStart)
		dst = binary.LittleEndian.AppendUint32(dst, op.EarlyZCount)
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(op.Opacity))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(op.BlurRadius))
		dst = appendRect(dst, op.BoundsPx)
		dst = appendPassEffectBytes(dst, op.ColorFilter, op.HasColorFilter, op.EffectMaterial, op.EffectPad, op.EffectTint, op.EffectU0, op.EffectU1, op.EffectU2, op.EffectTex, op.EffectFilterNearest)
	}
	return dst
}

func encodeCompLayers(dst []byte, layers []scene.CompositorLayer) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(layers)))
	for i := range layers {
		l := &layers[i]
		dst = binary.LittleEndian.AppendUint32(dst, l.ID)
		dst = append(dst, byte(l.Kind), byte(l.Flags), 0, 0)
		dst = binary.LittleEndian.AppendUint32(dst, uint32(l.ZOrder))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(l.Opacity))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(l.ClipRadius))
		dst = binary.LittleEndian.AppendUint16(dst, l.Material)
		dst = binary.LittleEndian.AppendUint64(dst, uint64(l.Handle))
		dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(l.Rect.X))
		dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(l.Rect.Y))
		dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(l.Rect.W))
		dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(l.Rect.H))
		dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(l.Clip.X))
		dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(l.Clip.Y))
		dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(l.Clip.W))
		dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(l.Clip.H))
	}
	return dst
}

func appendBytesIfChanged(dst, cur []byte, prev *[]byte, force bool) ([]byte, bool) {
	if !force && bytes.Equal(cur, *prev) {
		return dst, false
	}
	*prev = append((*prev)[:0], cur...)
	dst = append(dst, cur...)
	return dst, true
}

func boolByte(v bool) byte {
	if v {
		return 1
	}
	return 0
}

// EncodeFrame appends an encoded frame packet (including incremental Scene
// buffers, PagedAtlas deltas, and ImageCache deltas) to dst and returns it.
func (w *StreamWriter) EncodeFrame(dst []byte, plan *scene.FramePlan, res Resources, forceFull bool) ([]byte, error) {
	if plan == nil {
		return dst, ErrInvalidFrameStream
	}
	if !w.hasPrev {
		forceFull = true
	}
	if forceFull {
		w.atlasSync.Reset()
		w.lastWriteEpoch = 0
		w.lastEvictEpoch = 0
		clear(w.seenImages)
	}

	var frameFlags uint32
	if forceFull {
		frameFlags |= streamFlagFull
	}
	if plan.FullDamage {
		frameFlags |= streamFlagFullDamage
	}
	if plan.CurvesDirty {
		frameFlags |= streamFlagCurvesDirty
	}
	if plan.LayersDirty {
		frameFlags |= streamFlagLayersDirty
	}
	if plan.ClipsDirty {
		frameFlags |= streamFlagClipsDirty
	}
	if plan.StopsDirty {
		frameFlags |= streamFlagStopsDirty
	}
	if plan.SlabReallocated {
		frameFlags |= streamFlagSlabRealloc
	}
	if plan.IndirectDirty {
		frameFlags |= streamFlagIndirectDirty
	}
	if plan.Transforms3DDirty {
		frameFlags |= streamFlagTransforms3DDirty
	}

	hdrStart := len(dst)
	// Fixed header layout (78 bytes):
	//  0..8   magic "ETCHFRM1"
	//  8..12  version uint32
	// 12..16  frameFlags uint32
	// 16..20  secMask uint32 (patched at end)
	// 20..36  Viewport Rect
	// 36..40  Scale float32 bits
	// 40..44  BufferAge int32
	// 44..52  LayersVersion uint64
	// 52..60  LayersResolveSeq uint64
	// 60..68  LayerOrderSeq uint64
	// 68..70  PlanFlags uint16
	// 70..74  EarlyZTotalPrims uint32
	// 74..90  DamageUnion Rect
	dst = append(dst, streamMagic...)
	dst = binary.LittleEndian.AppendUint32(dst, streamVersion)
	dst = binary.LittleEndian.AppendUint32(dst, frameFlags)
	secMaskOff := len(dst)
	dst = binary.LittleEndian.AppendUint32(dst, 0)
	dst = appendRect(dst, plan.Viewport)
	dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(plan.Scale))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.BufferAge)))
	dst = binary.LittleEndian.AppendUint64(dst, plan.LayersVersion)
	dst = binary.LittleEndian.AppendUint64(dst, plan.LayersResolveSeq)
	dst = binary.LittleEndian.AppendUint64(dst, plan.LayerOrderSeq)
	dst = binary.LittleEndian.AppendUint16(dst, uint16(plan.Flags))
	dst = binary.LittleEndian.AppendUint32(dst, plan.EarlyZTotalPrims)
	dst = appendRect(dst, plan.DamageUnion)

	// Encode CompileStats (49 bytes fixed + optional skip reason bytes).
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.Stats.LiveChunks)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.Stats.LivePrimitives)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.Stats.VisibleChunks)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.Stats.BatchCount)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.Stats.PromotedLayers)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.Stats.DirtyPrimitives)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.Stats.DirtyParams)))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(int32(plan.Stats.DamageRectCount)))
	for _, ct := range plan.Stats.ClipTiers {
		dst = binary.LittleEndian.AppendUint16(dst, ct)
	}
	dst = binary.LittleEndian.AppendUint32(dst, plan.Stats.TileCacheHits)
	dst = binary.LittleEndian.AppendUint32(dst, plan.Stats.TileCacheMisses)
	skipReason := plan.Stats.EarlyZSkipReason
	if len(skipReason) > 255 {
		skipReason = skipReason[:255]
	}
	dst = append(dst, byte(len(skipReason)))
	if len(skipReason) > 0 {
		dst = append(dst, skipReason...)
	}

	var secMask uint32

	// Primitives (full vs SlabDirty spans).
	sendFullPrims := forceFull || !w.hasPrev || plan.SlabReallocated || len(plan.Primitives) != w.prevPrimLen || (len(plan.SlabDirty) == 0 && plan.Stats.DirtyPrimitives > 0)
	if sendFullPrims {
		secMask |= secPrimsFull
		dst = appendPODSlice(dst, plan.Primitives)
	} else if len(plan.SlabDirty) > 0 {
		secMask |= secPrimsDelta
		dst = appendSlabRanges(dst, plan.Primitives, plan.SlabDirty)
	}
	w.prevPrimLen = len(plan.Primitives)

	// Layers (full vs LayerDirty spans).
	sendFullLayers := forceFull || !w.hasPrev || len(plan.Layers) != w.prevLayerLen || (plan.LayersDirty && len(plan.LayerDirty) == 0)
	if sendFullLayers {
		secMask |= secLayersFull
		dst = appendPODSlice(dst, plan.Layers)
	} else if len(plan.LayerDirty) > 0 {
		secMask |= secLayersDelta
		dst = appendParamRanges(dst, plan.Layers, plan.LayerDirty)
	}
	w.prevLayerLen = len(plan.Layers)

	var wrote bool
	if dst, wrote = appendPODSliceIfChanged(dst, plan.CustomBindings, &w.prevCustomBinds, forceFull); wrote {
		frameFlags |= streamFlagCustomBindingsFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.LayerPaintRank, &w.prevLayerRank, forceFull); wrote {
		secMask |= secLayerRankFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.Clips, &w.prevClips, forceFull); wrote {
		secMask |= secClipsFull
	}

	// Params (full vs ParamDirty spans).
	sendFullParams := forceFull || !w.hasPrev || len(plan.Params) != w.prevParamLen
	if sendFullParams {
		secMask |= secParamsFull
		dst = appendPODSlice(dst, plan.Params)
	} else if len(plan.ParamDirty) > 0 {
		secMask |= secParamsDelta
		dst = appendParamRanges(dst, plan.Params, plan.ParamDirty)
	}
	w.prevParamLen = len(plan.Params)

	// Brushes (full vs BrushDirty spans).
	sendFullBrushes := forceFull || !w.hasPrev || len(plan.Brushes) != w.prevBrushLen
	if sendFullBrushes {
		secMask |= secBrushesFull
		dst = appendPODSlice(dst, plan.Brushes)
	} else if len(plan.BrushDirty) > 0 {
		secMask |= secBrushesDelta
		dst = appendParamRanges(dst, plan.Brushes, plan.BrushDirty)
	}
	w.prevBrushLen = len(plan.Brushes)

	if dst, wrote = appendPODSliceIfChanged(dst, plan.GradientStops, &w.prevStops, forceFull); wrote {
		secMask |= secStopsFull
	}

	// Curve tables: update when CurvesDirty or first time / non-empty length changed.
	curvesZero := len(plan.CurveShapes) == 0 && len(plan.CurveSegs) == 0 && len(plan.CurveBands) == 0 && len(plan.CurveIndices) == 0
	if forceFull || !w.hasPrev || plan.CurvesDirty || curvesZero != w.prevCurvesZero ||
		len(podSliceBytes(plan.CurveShapes)) != len(w.prevCurveShapes) ||
		len(podSliceBytes(plan.CurveSegs)) != len(w.prevCurveSegs) ||
		len(podSliceBytes(plan.CurveBands)) != len(w.prevCurveBands) ||
		len(podSliceBytes(plan.CurveIndices)) != len(w.prevCurveIdx) {
		if !(curvesZero && w.prevCurvesZero && !forceFull) {
			secMask |= secCurvesFull
			dst = appendPODSlice(dst, plan.CurveShapes)
			dst = appendPODSlice(dst, plan.CurveSegs)
			dst = appendPODSlice(dst, plan.CurveBands)
			dst = appendPODSlice(dst, plan.CurveIndices)
			w.prevCurveShapes = append(w.prevCurveShapes[:0], podSliceBytes(plan.CurveShapes)...)
			w.prevCurveSegs = append(w.prevCurveSegs[:0], podSliceBytes(plan.CurveSegs)...)
			w.prevCurveBands = append(w.prevCurveBands[:0], podSliceBytes(plan.CurveBands)...)
			w.prevCurveIdx = append(w.prevCurveIdx[:0], podSliceBytes(plan.CurveIndices)...)
		}
	}
	w.prevCurvesZero = curvesZero

	if dst, wrote = appendPODSliceIfChanged(dst, plan.Transforms3D, &w.prevTransforms, forceFull); wrote {
		secMask |= secTransforms3DFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.Batches, &w.prevBatches, forceFull); wrote {
		secMask |= secBatchesFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.BatchBounds, &w.prevBatchB, forceFull); wrote {
		secMask |= secBatchBoundsFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.EarlyZBatches, &w.prevEZBatches, forceFull); wrote {
		secMask |= secEarlyZBatchesFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.EarlyZBatchBounds, &w.prevEZBounds, forceFull); wrote {
		secMask |= secEarlyZBoundsFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.EarlyZOrders, &w.prevEZOrders, forceFull); wrote {
		secMask |= secEarlyZOrdersFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.IndirectGroups, &w.prevIndGroups, forceFull); wrote {
		secMask |= secIndirectGroupsFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.PrimIndices, &w.prevPrimIdx, forceFull); wrote {
		secMask |= secPrimIndicesFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.PrimDepths, &w.prevPrimDepth, forceFull); wrote {
		secMask |= secPrimDepthsFull
	}

	w.tmpBuf = encodePasses(w.tmpBuf[:0], plan.Passes)
	if dst, wrote = appendBytesIfChanged(dst, w.tmpBuf, &w.prevPasses, forceFull); wrote {
		secMask |= secPassesFull
	}
	w.tmpBuf = encodePassOps(w.tmpBuf[:0], plan.PassOps)
	if dst, wrote = appendBytesIfChanged(dst, w.tmpBuf, &w.prevPassOps, forceFull); wrote {
		secMask |= secPassOpsFull
	}
	if dst, wrote = appendPODSliceIfChanged(dst, plan.CachedLayers, &w.prevCached, forceFull); wrote {
		secMask |= secCachedLayersFull
	}
	w.tmpBuf = encodeCompLayers(w.tmpBuf[:0], plan.CompositorLayers)
	if dst, wrote = appendBytesIfChanged(dst, w.tmpBuf, &w.prevCompLayers, forceFull); wrote {
		secMask |= secCompLayersFull
	}

	if len(plan.SlabDirty) > 0 {
		secMask |= secSlabDirty
		dst = appendPODSlice(dst, plan.SlabDirty)
	}
	if len(plan.ParamDirty) > 0 {
		secMask |= secParamDirty
		dst = appendPODSlice(dst, plan.ParamDirty)
	}
	if len(plan.BrushDirty) > 0 {
		secMask |= secBrushDirty
		dst = appendPODSlice(dst, plan.BrushDirty)
	}
	if len(plan.LayerDirty) > 0 {
		secMask |= secLayerDirty
		dst = appendPODSlice(dst, plan.LayerDirty)
	}
	if len(plan.DamageRects) > 0 {
		secMask |= secDamageRects
		dst = binary.LittleEndian.AppendUint32(dst, uint32(len(plan.DamageRects)))
		for _, r := range plan.DamageRects {
			dst = appendRect(dst, r)
		}
	}

	// Atlas deltas via AtlasSync.
	w.atlasUp.reset()
	if res.MaskAtlas != nil || res.ShapeAtlas != nil || res.ColorAtlas != nil {
		w.atlasSync.Sync(res, &w.atlasUp)
	}
	if w.atlasUp.opCount > 0 {
		secMask |= secAtlasOps
		dst = binary.LittleEndian.AppendUint32(dst, w.atlasUp.opCount)
		dst = append(dst, w.atlasUp.buf...)
	}

	// ImageCache deltas guarded by atomic WriteEpoch/EvictEpoch.
	if res.Images != nil {
		we := res.Images.WriteEpoch()
		ee := res.Images.EvictEpoch()
		if forceFull || we != w.lastWriteEpoch || ee != w.lastEvictEpoch {
			if w.seenImages == nil {
				w.seenImages = make(map[uint16]uint64, 16)
			}
			w.liveImageIDs = w.liveImageIDs[:0]
			w.delImageIDs = w.delImageIDs[:0]
			w.tmpBuf = w.tmpBuf[:0]
			var imgOpCount uint32

			res.Images.ForEach(func(e ImageEntry) bool {
				w.liveImageIDs = append(w.liveImageIDs, e.ID)
				if prevGen, ok := w.seenImages[e.ID]; ok && prevGen == e.Generation && !forceFull {
					return true
				}
				w.seenImages[e.ID] = e.Generation
				imgOpCount++
				w.tmpBuf = append(w.tmpBuf, imageOpPut, byte(e.Format))
				w.tmpBuf = binary.LittleEndian.AppendUint16(w.tmpBuf, e.ID)
				w.tmpBuf = binary.LittleEndian.AppendUint64(w.tmpBuf, e.Generation)
				w.tmpBuf = binary.LittleEndian.AppendUint32(w.tmpBuf, uint32(e.Width))
				w.tmpBuf = binary.LittleEndian.AppendUint32(w.tmpBuf, uint32(e.Height))
				w.tmpBuf = binary.LittleEndian.AppendUint32(w.tmpBuf, uint32(e.Stride))
				w.tmpBuf = binary.LittleEndian.AppendUint32(w.tmpBuf, uint32(len(e.Pix)))
				w.tmpBuf = append(w.tmpBuf, e.Pix...)
				return true
			})

			for id := range w.seenImages {
				found := false
				for _, liveID := range w.liveImageIDs {
					if liveID == id {
						found = true
						break
					}
				}
				if !found {
					w.delImageIDs = append(w.delImageIDs, id)
				}
			}
			for _, id := range w.delImageIDs {
				delete(w.seenImages, id)
				imgOpCount++
				w.tmpBuf = append(w.tmpBuf, imageOpDel)
				w.tmpBuf = binary.LittleEndian.AppendUint16(w.tmpBuf, id)
			}

			w.lastWriteEpoch = we
			w.lastEvictEpoch = ee
			if imgOpCount > 0 {
				secMask |= secImageOps
				dst = binary.LittleEndian.AppendUint32(dst, imgOpCount)
				dst = append(dst, w.tmpBuf...)
			}
		}
	}

	_ = hdrStart
	binary.LittleEndian.PutUint32(dst[hdrStart+12:hdrStart+16], frameFlags)
	binary.LittleEndian.PutUint32(dst[secMaskOff:secMaskOff+4], secMask)
	w.hasPrev = true
	return dst, nil
}
