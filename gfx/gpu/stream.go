package gpu

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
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
	r.buf = append(r.buf, make([]byte, need)...)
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

func readRect(src []byte, off *int) (image.Rectangle, bool) {
	if *off+16 > len(src) {
		return image.Rectangle{}, false
	}
	b := src[*off : *off+16]
	*off += 16
	return image.Rectangle{
		Min: image.Point{X: int(int32(binary.LittleEndian.Uint32(b[0:4]))), Y: int(int32(binary.LittleEndian.Uint32(b[4:8])))},
		Max: image.Point{X: int(int32(binary.LittleEndian.Uint32(b[8:12]))), Y: int(int32(binary.LittleEndian.Uint32(b[12:16])))},
	}, true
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

func growSliceCap[T any](s *[]T, n int) []T {
	if n == 0 {
		*s = (*s)[:0]
		return *s
	}
	if cap(*s) < n {
		*s = make([]T, n)
	} else {
		*s = (*s)[:n]
	}
	return *s
}

func readPODSlice[T any](src []byte, off *int, dst *[]T) error {
	if *off+8 > len(src) {
		return ErrInvalidFrameStream
	}
	cnt := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
	elem := binary.LittleEndian.Uint32(src[*off+4 : *off+8])
	*off += 8
	var zero T
	wantElem := uint32(unsafe.Sizeof(zero))
	if elem != wantElem || cnt < 0 {
		return ErrInvalidFrameStream
	}
	byteLen := cnt * int(wantElem)
	if byteLen < 0 || *off+byteLen > len(src) {
		return ErrInvalidFrameStream
	}
	out := growSliceCap(dst, cnt)
	if byteLen > 0 {
		copy(podSliceBytes(out), src[*off:*off+byteLen])
		*off += byteLen
	}
	return nil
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

func readPODSpans[T any](src []byte, off *int, dst []T) error {
	if *off+8 > len(src) {
		return ErrInvalidFrameStream
	}
	elem := binary.LittleEndian.Uint32(src[*off : *off+4])
	rcnt := int(binary.LittleEndian.Uint32(src[*off+4 : *off+8]))
	*off += 8
	var zero T
	wantElem := uint32(unsafe.Sizeof(zero))
	if elem != wantElem || rcnt < 0 {
		return ErrInvalidFrameStream
	}
	for range rcnt {
		if *off+8 > len(src) {
			return ErrInvalidFrameStream
		}
		start := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
		cnt := int(binary.LittleEndian.Uint32(src[*off+4 : *off+8]))
		*off += 8
		if start < 0 || cnt < 0 || start+cnt > len(dst) {
			return ErrInvalidFrameStream
		}
		byteLen := cnt * int(wantElem)
		if byteLen < 0 || *off+byteLen > len(src) {
			return ErrInvalidFrameStream
		}
		if byteLen > 0 {
			copy(podSliceBytes(dst[start:start+cnt]), src[*off:*off+byteLen])
			*off += byteLen
		}
	}
	return nil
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
		dst = appendRect(dst, p.BoundsPx)
	}
	return dst
}

func decodePasses(src []byte, off *int, dst *[]scene.PassNode) error {
	if *off+4 > len(src) {
		return ErrInvalidFrameStream
	}
	n := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
	*off += 4
	if n < 0 {
		return ErrInvalidFrameStream
	}
	out := growSliceCap(dst, n)
	for i := range out {
		if *off+46 > len(src) {
			return ErrInvalidFrameStream
		}
		b := src[*off:]
		*off += 30
		r, ok := readRect(src, off)
		if !ok {
			return ErrInvalidFrameStream
		}
		out[i] = scene.PassNode{
			Kind:             scene.PassKind(b[0]),
			Blend:            scene.BlendMode(b[1]),
			MaskMode:         scene.MaskMode(b[2]),
			NeedsDstCopy:     b[3] != 0,
			LayerID:          scene.LayerID(binary.LittleEndian.Uint16(b[4:6])),
			ParentPass:       binary.LittleEndian.Uint16(b[6:8]),
			MaskPass:         binary.LittleEndian.Uint16(b[8:10]),
			Opacity:          math.Float32frombits(binary.LittleEndian.Uint32(b[10:14])),
			BlurRadius:       math.Float32frombits(binary.LittleEndian.Uint32(b[14:18])),
			OpStart:          binary.LittleEndian.Uint32(b[18:22]),
			OpCount:          binary.LittleEndian.Uint32(b[22:26]),
			EarlyZTotalPrims: binary.LittleEndian.Uint32(b[26:30]),
			BoundsPx:         r,
		}
	}
	return nil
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
	}
	return dst
}

func decodePassOps(src []byte, off *int, dst *[]scene.PassOp) error {
	if *off+4 > len(src) {
		return ErrInvalidFrameStream
	}
	n := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
	*off += 4
	if n < 0 {
		return ErrInvalidFrameStream
	}
	out := growSliceCap(dst, n)
	for i := range out {
		if *off+48 > len(src) {
			return ErrInvalidFrameStream
		}
		b := src[*off:]
		*off += 32
		r, ok := readRect(src, off)
		if !ok {
			return ErrInvalidFrameStream
		}
		out[i] = scene.PassOp{
			Kind:        scene.PassOpKind(b[0]),
			Blend:       scene.BlendMode(b[1]),
			MaskMode:    scene.MaskMode(b[2]),
			PassIndex:   binary.LittleEndian.Uint16(b[4:6]),
			MaskPass:    binary.LittleEndian.Uint16(b[6:8]),
			BatchStart:  binary.LittleEndian.Uint32(b[8:12]),
			BatchCount:  binary.LittleEndian.Uint32(b[12:16]),
			EarlyZStart: binary.LittleEndian.Uint32(b[16:20]),
			EarlyZCount: binary.LittleEndian.Uint32(b[20:24]),
			Opacity:     math.Float32frombits(binary.LittleEndian.Uint32(b[24:28])),
			BlurRadius:  math.Float32frombits(binary.LittleEndian.Uint32(b[28:32])),
			BoundsPx:    r,
		}
	}
	return nil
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

func decodeCompLayers(src []byte, off *int, dst *[]scene.CompositorLayer) error {
	if *off+4 > len(src) {
		return ErrInvalidFrameStream
	}
	n := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
	*off += 4
	if n < 0 {
		return ErrInvalidFrameStream
	}
	out := growSliceCap(dst, n)
	for i := range out {
		if *off+94 > len(src) {
			return ErrInvalidFrameStream
		}
		b := src[*off : *off+94]
		*off += 94
		out[i] = scene.CompositorLayer{
			ID:         binary.LittleEndian.Uint32(b[0:4]),
			Kind:       scene.CompositorLayerKind(b[4]),
			Flags:      scene.CompositorLayerFlags(b[5]),
			ZOrder:     int32(binary.LittleEndian.Uint32(b[8:12])),
			Opacity:    math.Float32frombits(binary.LittleEndian.Uint32(b[12:16])),
			ClipRadius: math.Float32frombits(binary.LittleEndian.Uint32(b[16:20])),
			Material:   binary.LittleEndian.Uint16(b[20:22]),
			Handle:     uintptr(binary.LittleEndian.Uint64(b[22:30])),
			Rect: geom.RectF{
				X: math.Float64frombits(binary.LittleEndian.Uint64(b[30:38])),
				Y: math.Float64frombits(binary.LittleEndian.Uint64(b[38:46])),
				W: math.Float64frombits(binary.LittleEndian.Uint64(b[46:54])),
				H: math.Float64frombits(binary.LittleEndian.Uint64(b[54:62])),
			},
			Clip: geom.RectF{
				X: math.Float64frombits(binary.LittleEndian.Uint64(b[62:70])),
				Y: math.Float64frombits(binary.LittleEndian.Uint64(b[70:78])),
				W: math.Float64frombits(binary.LittleEndian.Uint64(b[78:86])),
				H: math.Float64frombits(binary.LittleEndian.Uint64(b[86:94])),
			},
		}
	}
	return nil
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

	// Encode CompileStats (40 bytes fixed).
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
	binary.LittleEndian.PutUint32(dst[secMaskOff:secMaskOff+4], secMask)
	w.hasPrev = true
	return dst, nil
}

// StreamReader decodes binary frame packets written by StreamWriter into a
// caller-owned destination FramePlan and mirror Resources.
type StreamReader struct {
	// MaxAllowedPage optionally rejects incoming atlas page IDs >= MaxAllowedPage
	// (0 allows all pages up to atlas.MaxPages). Useful when a host reserves the
	// highest atlas page slot for its own overlays.
	MaxAllowedPage atlas.PageID

	// GenOffset is added to decoded atlas page and image generations so a
	// persistent downstream GPU renderer never observes generation collisions
	// when a new upstream producer restarts its generation counters at 1.
	GenOffset uint64
}

func (r *StreamReader) remapGen(gen uint64) uint64 {
	eff := gen + r.GenOffset
	if eff == 0 {
		eff = 1
	}
	return eff
}

// DecodeFrame applies an encoded frame packet onto dstPlan and dstRes.
func (r *StreamReader) DecodeFrame(src []byte, dstPlan *scene.FramePlan, dstRes Resources) (full bool, err error) {
	if dstPlan == nil || len(src) < 130 || string(src[:8]) != streamMagic {
		return false, ErrInvalidFrameStream
	}
	ver := binary.LittleEndian.Uint32(src[8:12])
	if ver != streamVersion {
		return false, ErrInvalidFrameStream
	}
	frameFlags := binary.LittleEndian.Uint32(src[12:16])
	secMask := binary.LittleEndian.Uint32(src[16:20])
	off := 20

	vp, ok := readRect(src, &off)
	if !ok || off+54 > len(src) {
		return false, ErrInvalidFrameStream
	}
	scale := math.Float32frombits(binary.LittleEndian.Uint32(src[off : off+4]))
	bufAge := int(int32(binary.LittleEndian.Uint32(src[off+4 : off+8])))
	layersVer := binary.LittleEndian.Uint64(src[off+8 : off+16])
	layersResolveSeq := binary.LittleEndian.Uint64(src[off+16 : off+24])
	layerOrderSeq := binary.LittleEndian.Uint64(src[off+24 : off+32])
	planFlags := scene.PlanFlags(binary.LittleEndian.Uint16(src[off+32 : off+34]))
	earlyZTotal := binary.LittleEndian.Uint32(src[off+34 : off+38])
	off += 38

	dmgUnion, ok := readRect(src, &off)
	if !ok || off+40 > len(src) {
		return false, ErrInvalidFrameStream
	}
	sb := src[off : off+40]
	off += 40
	stats := scene.CompileStats{
		LiveChunks:      int(int32(binary.LittleEndian.Uint32(sb[0:4]))),
		LivePrimitives:  int(int32(binary.LittleEndian.Uint32(sb[4:8]))),
		VisibleChunks:   int(int32(binary.LittleEndian.Uint32(sb[8:12]))),
		BatchCount:      int(int32(binary.LittleEndian.Uint32(sb[12:16]))),
		PromotedLayers:  int(int32(binary.LittleEndian.Uint32(sb[16:20]))),
		DirtyPrimitives: int(int32(binary.LittleEndian.Uint32(sb[20:24]))),
		DirtyParams:     int(int32(binary.LittleEndian.Uint32(sb[24:28]))),
		DamageRectCount: int(int32(binary.LittleEndian.Uint32(sb[28:32]))),
		ClipTiers: [4]uint16{
			binary.LittleEndian.Uint16(sb[32:34]),
			binary.LittleEndian.Uint16(sb[34:36]),
			binary.LittleEndian.Uint16(sb[36:38]),
			binary.LittleEndian.Uint16(sb[38:40]),
		},
	}

	full = frameFlags&streamFlagFull != 0
	dstPlan.Viewport = vp
	dstPlan.Scale = scale
	dstPlan.BufferAge = bufAge
	dstPlan.LayersVersion = layersVer
	dstPlan.LayersResolveSeq = layersResolveSeq
	dstPlan.LayerOrderSeq = layerOrderSeq
	dstPlan.Flags = planFlags
	dstPlan.EarlyZTotalPrims = earlyZTotal
	dstPlan.DamageUnion = dmgUnion
	dstPlan.FullDamage = frameFlags&streamFlagFullDamage != 0
	dstPlan.CurvesDirty = frameFlags&streamFlagCurvesDirty != 0
	dstPlan.LayersDirty = frameFlags&streamFlagLayersDirty != 0
	dstPlan.ClipsDirty = frameFlags&streamFlagClipsDirty != 0
	dstPlan.StopsDirty = frameFlags&streamFlagStopsDirty != 0
	dstPlan.SlabReallocated = frameFlags&streamFlagSlabRealloc != 0
	dstPlan.IndirectDirty = frameFlags&streamFlagIndirectDirty != 0
	dstPlan.Transforms3DDirty = frameFlags&streamFlagTransforms3DDirty != 0
	dstPlan.Stats = stats

	if secMask&secPrimsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.Primitives); err != nil {
			return full, err
		}
	} else if secMask&secPrimsDelta != 0 {
		if err := readPODSpans(src, &off, dstPlan.Primitives); err != nil {
			return full, err
		}
	}
	if secMask&secLayersFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.Layers); err != nil {
			return full, err
		}
	} else if secMask&secLayersDelta != 0 {
		if err := readPODSpans(src, &off, dstPlan.Layers); err != nil {
			return full, err
		}
	}
	if secMask&secLayerRankFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.LayerPaintRank); err != nil {
			return full, err
		}
	}
	if secMask&secClipsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.Clips); err != nil {
			return full, err
		}
	}
	if secMask&secParamsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.Params); err != nil {
			return full, err
		}
	} else if secMask&secParamsDelta != 0 {
		if err := readPODSpans(src, &off, dstPlan.Params); err != nil {
			return full, err
		}
	}
	if secMask&secBrushesFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.Brushes); err != nil {
			return full, err
		}
	} else if secMask&secBrushesDelta != 0 {
		if err := readPODSpans(src, &off, dstPlan.Brushes); err != nil {
			return full, err
		}
	}
	if secMask&secStopsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.GradientStops); err != nil {
			return full, err
		}
	}
	if secMask&secCurvesFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.CurveShapes); err != nil {
			return full, err
		}
		if err := readPODSlice(src, &off, &dstPlan.CurveSegs); err != nil {
			return full, err
		}
		if err := readPODSlice(src, &off, &dstPlan.CurveBands); err != nil {
			return full, err
		}
		if err := readPODSlice(src, &off, &dstPlan.CurveIndices); err != nil {
			return full, err
		}
	}
	if secMask&secTransforms3DFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.Transforms3D); err != nil {
			return full, err
		}
	}
	if secMask&secBatchesFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.Batches); err != nil {
			return full, err
		}
	}
	if secMask&secBatchBoundsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.BatchBounds); err != nil {
			return full, err
		}
	}
	if secMask&secEarlyZBatchesFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.EarlyZBatches); err != nil {
			return full, err
		}
	}
	if secMask&secEarlyZBoundsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.EarlyZBatchBounds); err != nil {
			return full, err
		}
	}
	if secMask&secEarlyZOrdersFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.EarlyZOrders); err != nil {
			return full, err
		}
	}
	if secMask&secIndirectGroupsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.IndirectGroups); err != nil {
			return full, err
		}
	}
	if secMask&secPrimIndicesFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.PrimIndices); err != nil {
			return full, err
		}
	}
	if secMask&secPrimDepthsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.PrimDepths); err != nil {
			return full, err
		}
	}
	if secMask&secPassesFull != 0 {
		if err := decodePasses(src, &off, &dstPlan.Passes); err != nil {
			return full, err
		}
	}
	if secMask&secPassOpsFull != 0 {
		if err := decodePassOps(src, &off, &dstPlan.PassOps); err != nil {
			return full, err
		}
	}
	if secMask&secCachedLayersFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.CachedLayers); err != nil {
			return full, err
		}
	}
	if secMask&secCompLayersFull != 0 {
		if err := decodeCompLayers(src, &off, &dstPlan.CompositorLayers); err != nil {
			return full, err
		}
	}

	if secMask&secSlabDirty != 0 {
		if err := readPODSlice(src, &off, &dstPlan.SlabDirty); err != nil {
			return full, err
		}
	} else {
		dstPlan.SlabDirty = dstPlan.SlabDirty[:0]
	}
	if secMask&secParamDirty != 0 {
		if err := readPODSlice(src, &off, &dstPlan.ParamDirty); err != nil {
			return full, err
		}
	} else {
		dstPlan.ParamDirty = dstPlan.ParamDirty[:0]
	}
	if secMask&secBrushDirty != 0 {
		if err := readPODSlice(src, &off, &dstPlan.BrushDirty); err != nil {
			return full, err
		}
	} else {
		dstPlan.BrushDirty = dstPlan.BrushDirty[:0]
	}
	if secMask&secLayerDirty != 0 {
		if err := readPODSlice(src, &off, &dstPlan.LayerDirty); err != nil {
			return full, err
		}
	} else {
		dstPlan.LayerDirty = dstPlan.LayerDirty[:0]
	}
	if secMask&secDamageRects != 0 {
		if off+4 > len(src) {
			return full, ErrInvalidFrameStream
		}
		rcnt := int(binary.LittleEndian.Uint32(src[off : off+4]))
		off += 4
		if rcnt < 0 {
			return full, ErrInvalidFrameStream
		}
		rects := growSliceCap(&dstPlan.DamageRects, rcnt)
		for i := range rects {
			dr, ok := readRect(src, &off)
			if !ok {
				return full, ErrInvalidFrameStream
			}
			rects[i] = dr
		}
	} else {
		dstPlan.DamageRects = dstPlan.DamageRects[:0]
	}

	// Ensure downstream GPU slab/table uploaders receive full upload ranges
	// whenever full tables were sent.
	if full || secMask&secPrimsFull != 0 {
		dstPlan.SlabReallocated = true
		if len(dstPlan.Primitives) > 0 && len(dstPlan.SlabDirty) == 0 {
			dstPlan.SlabDirty = append(dstPlan.SlabDirty[:0], scene.SlabRange{Start: 0, Count: uint32(len(dstPlan.Primitives))})
		}
	}
	if (full || secMask&secParamsFull != 0) && len(dstPlan.Params) > 0 && len(dstPlan.ParamDirty) == 0 {
		dstPlan.ParamDirty = append(dstPlan.ParamDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dstPlan.Params))})
	}
	if (full || secMask&secBrushesFull != 0) && len(dstPlan.Brushes) > 0 && len(dstPlan.BrushDirty) == 0 {
		dstPlan.BrushDirty = append(dstPlan.BrushDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dstPlan.Brushes))})
	}
	if full || secMask&secLayersFull != 0 {
		dstPlan.LayersDirty = true
		if len(dstPlan.Layers) > 0 && len(dstPlan.LayerDirty) == 0 {
			dstPlan.LayerDirty = append(dstPlan.LayerDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dstPlan.Layers))})
		}
	}
	if full {
		dstPlan.ClipsDirty = len(dstPlan.Clips) > 0
		dstPlan.StopsDirty = len(dstPlan.GradientStops) > 0
		dstPlan.CurvesDirty = len(dstPlan.CurveShapes) > 0
		dstPlan.Transforms3DDirty = len(dstPlan.Transforms3D) > 0
		dstPlan.IndirectDirty = len(dstPlan.IndirectGroups) > 0
	}

	maxPage := atlas.PageID(atlas.MaxPages)
	if r.MaxAllowedPage > 0 && r.MaxAllowedPage < maxPage {
		maxPage = r.MaxAllowedPage
	}

	if secMask&secAtlasOps != 0 {
		if off+4 > len(src) {
			return full, ErrInvalidFrameStream
		}
		opCount := int(binary.LittleEndian.Uint32(src[off : off+4]))
		off += 4
		if opCount < 0 {
			return full, ErrInvalidFrameStream
		}
		if dstRes.AtlasLocker != nil {
			dstRes.AtlasLocker.Lock()
		}
		for range opCount {
			if off+4 > len(src) {
				if dstRes.AtlasLocker != nil {
					dstRes.AtlasLocker.Unlock()
				}
				return full, ErrInvalidFrameStream
			}
			op := src[off]
			kind := scene.AtlasKind(src[off+1])
			pageID := atlas.PageID(binary.LittleEndian.Uint16(src[off+2 : off+4]))
			off += 4
			pa := dstRes.AtlasFor(kind)
			allowed := pageID < maxPage
			switch op {
			case atlasOpEnsure:
				if off+20 > len(src) {
					if dstRes.AtlasLocker != nil {
						dstRes.AtlasLocker.Unlock()
					}
					return full, ErrInvalidFrameStream
				}
				w := int(binary.LittleEndian.Uint32(src[off : off+4]))
				h := int(binary.LittleEndian.Uint32(src[off+4 : off+8]))
				bpp := int(binary.LittleEndian.Uint32(src[off+8 : off+12]))
				gen := binary.LittleEndian.Uint64(src[off+12 : off+20])
				off += 20
				if allowed && pa != nil {
					pa.EnsurePageSnapshot(pageID, w, h, bpp, r.remapGen(gen))
				}
			case atlasOpUpload:
				if off+8 > len(src) {
					if dstRes.AtlasLocker != nil {
						dstRes.AtlasLocker.Unlock()
					}
					return full, ErrInvalidFrameStream
				}
				gen := binary.LittleEndian.Uint64(src[off : off+8])
				off += 8
				rect, ok := readRect(src, &off)
				if !ok || off+4 > len(src) {
					if dstRes.AtlasLocker != nil {
						dstRes.AtlasLocker.Unlock()
					}
					return full, ErrInvalidFrameStream
				}
				nbytes := int(binary.LittleEndian.Uint32(src[off : off+4]))
				off += 4
				if nbytes < 0 || off+nbytes > len(src) {
					if dstRes.AtlasLocker != nil {
						dstRes.AtlasLocker.Unlock()
					}
					return full, ErrInvalidFrameStream
				}
				pix := src[off : off+nbytes]
				off += nbytes
				if allowed && pa != nil {
					bpp := 1
					if kind == scene.AtlasColor {
						bpp = 4
					}
					pa.ApplyRect(pageID, r.remapGen(gen), rect, pix, rect.Dx()*bpp)
				}
			case atlasOpRelease:
				if allowed && pa != nil {
					pa.ReleasePageSnapshot(pageID)
				}
			default:
				if dstRes.AtlasLocker != nil {
					dstRes.AtlasLocker.Unlock()
				}
				return full, ErrInvalidFrameStream
			}
		}
		if dstRes.AtlasLocker != nil {
			dstRes.AtlasLocker.Unlock()
		}
	}

	if secMask&secImageOps != 0 {
		if off+4 > len(src) {
			return full, ErrInvalidFrameStream
		}
		imgOpCount := int(binary.LittleEndian.Uint32(src[off : off+4]))
		off += 4
		if imgOpCount < 0 {
			return full, ErrInvalidFrameStream
		}
		for range imgOpCount {
			if off >= len(src) {
				return full, ErrInvalidFrameStream
			}
			op := src[off]
			off++
			switch op {
			case imageOpPut:
				if off+27 > len(src) {
					return full, ErrInvalidFrameStream
				}
				format := ImageFormat(src[off])
				id := binary.LittleEndian.Uint16(src[off+1 : off+3])
				gen := binary.LittleEndian.Uint64(src[off+3 : off+11])
				w := int(binary.LittleEndian.Uint32(src[off+11 : off+15]))
				h := int(binary.LittleEndian.Uint32(src[off+15 : off+19]))
				stride := int(binary.LittleEndian.Uint32(src[off+19 : off+23]))
				nbytes := int(binary.LittleEndian.Uint32(src[off+23 : off+27]))
				off += 27
				if nbytes < 0 || off+nbytes > len(src) {
					return full, ErrInvalidFrameStream
				}
				pix := src[off : off+nbytes]
				off += nbytes
				if dstRes.Images != nil {
					dstRes.Images.PutSnapshot(id, r.remapGen(gen), w, h, stride, format, pix)
				}
			case imageOpDel:
				if off+2 > len(src) {
					return full, ErrInvalidFrameStream
				}
				id := binary.LittleEndian.Uint16(src[off : off+2])
				off += 2
				if dstRes.Images != nil {
					dstRes.Images.Delete(id)
				}
			default:
				return full, ErrInvalidFrameStream
			}
		}
	}

	if off != len(src) {
		return full, ErrInvalidFrameStream
	}
	return full, nil
}
