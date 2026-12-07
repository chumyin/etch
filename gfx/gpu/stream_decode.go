package gpu

import (
	"encoding/binary"
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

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

const passEffectWireSize = 78

func readPassEffectBytes(src []byte, off *int) (cf [3]float32, hasCF bool, mat uint16, pad float32, tint uint32, u0, u1, u2 [4]float32, tex [3]uint16, nearest bool, ok bool) {
	if *off+passEffectWireSize > len(src) {
		return cf, false, 0, 0, 0, u0, u1, u2, tex, false, false
	}
	b := src[*off : *off+passEffectWireSize]
	*off += passEffectWireSize
	for i := range cf {
		cf[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4 : i*4+4]))
	}
	hasCF = b[12] != 0
	nearest = b[13] != 0
	mat = binary.LittleEndian.Uint16(b[14:16])
	pad = math.Float32frombits(binary.LittleEndian.Uint32(b[16:20]))
	tint = binary.LittleEndian.Uint32(b[20:24])
	for i := range 4 {
		u0[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[24+i*4 : 28+i*4]))
		u1[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[40+i*4 : 44+i*4]))
		u2[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[56+i*4 : 60+i*4]))
	}
	for i := range 3 {
		tex[i] = binary.LittleEndian.Uint16(b[72+i*2 : 74+i*2])
	}
	return cf, hasCF, mat, pad, tint, u0, u1, u2, tex, nearest, true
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
		if *off+49 > len(src) {
			return ErrInvalidFrameStream
		}
		b := src[*off:]
		*off += 33
		r, ok := readRect(src, off)
		if !ok {
			return ErrInvalidFrameStream
		}
		cf, hasCF, mat, pad, tint, u0, u1, u2, tex, nearest, ok := readPassEffectBytes(src, off)
		if !ok {
			return ErrInvalidFrameStream
		}
		out[i] = scene.PassNode{
			Kind:                scene.PassKind(b[0]),
			Blend:               scene.BlendMode(b[1]),
			MaskMode:            scene.MaskMode(b[2]),
			NeedsDstCopy:        b[3] != 0,
			LayerID:             scene.LayerID(binary.LittleEndian.Uint16(b[4:6])),
			ParentPass:          binary.LittleEndian.Uint16(b[6:8]),
			MaskPass:            binary.LittleEndian.Uint16(b[8:10]),
			Opacity:             math.Float32frombits(binary.LittleEndian.Uint32(b[10:14])),
			BlurRadius:          math.Float32frombits(binary.LittleEndian.Uint32(b[14:18])),
			OpStart:             binary.LittleEndian.Uint32(b[18:22]),
			OpCount:             binary.LittleEndian.Uint32(b[22:26]),
			EarlyZTotalPrims:    binary.LittleEndian.Uint32(b[26:30]),
			ExportID:            binary.LittleEndian.Uint16(b[30:32]),
			ExportOnly:          b[32] != 0,
			BoundsPx:            r,
			ColorFilter:         cf,
			HasColorFilter:      hasCF,
			EffectMaterial:      mat,
			EffectPad:           pad,
			EffectTint:          tint,
			EffectU0:            u0,
			EffectU1:            u1,
			EffectU2:            u2,
			EffectTex:           tex,
			EffectFilterNearest: nearest,
		}
	}
	return nil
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
		cf, hasCF, mat, pad, tint, u0, u1, u2, tex, nearest, ok := readPassEffectBytes(src, off)
		if !ok {
			return ErrInvalidFrameStream
		}
		out[i] = scene.PassOp{
			Kind:                scene.PassOpKind(b[0]),
			Blend:               scene.BlendMode(b[1]),
			MaskMode:            scene.MaskMode(b[2]),
			PassIndex:           binary.LittleEndian.Uint16(b[4:6]),
			MaskPass:            binary.LittleEndian.Uint16(b[6:8]),
			BatchStart:          binary.LittleEndian.Uint32(b[8:12]),
			BatchCount:          binary.LittleEndian.Uint32(b[12:16]),
			EarlyZStart:         binary.LittleEndian.Uint32(b[16:20]),
			EarlyZCount:         binary.LittleEndian.Uint32(b[20:24]),
			Opacity:             math.Float32frombits(binary.LittleEndian.Uint32(b[24:28])),
			BlurRadius:          math.Float32frombits(binary.LittleEndian.Uint32(b[28:32])),
			BoundsPx:            r,
			ColorFilter:         cf,
			HasColorFilter:      hasCF,
			EffectMaterial:      mat,
			EffectPad:           pad,
			EffectTint:          tint,
			EffectU0:            u0,
			EffectU1:            u1,
			EffectU2:            u2,
			EffectTex:           tex,
			EffectFilterNearest: nearest,
		}
	}
	return nil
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
	if !ok || off+49 > len(src) {
		return false, ErrInvalidFrameStream
	}
	sb := src[off : off+49]
	off += 49
	skipLen := int(sb[48])
	if off+skipLen > len(src) {
		return false, ErrInvalidFrameStream
	}
	var earlyZSkip string
	if skipLen > 0 {
		switch string(src[off : off+skipLen]) {
		case "empty":
			earlyZSkip = "empty"
		case "no-opaque-candidates":
			earlyZSkip = "no-opaque-candidates"
		case "too-few-opaque":
			earlyZSkip = "too-few-opaque"
		case "too-few-prims":
			earlyZSkip = "too-few-prims"
		case "no-overlap":
			earlyZSkip = "no-overlap"
		case "below-coverage-threshold":
			earlyZSkip = "below-coverage-threshold"
		default:
			earlyZSkip = string(src[off : off+skipLen])
		}
		off += skipLen
	}
	stats := scene.CompileStats{
		LiveChunks:       int(int32(binary.LittleEndian.Uint32(sb[0:4]))),
		LivePrimitives:   int(int32(binary.LittleEndian.Uint32(sb[4:8]))),
		VisibleChunks:    int(int32(binary.LittleEndian.Uint32(sb[8:12]))),
		BatchCount:       int(int32(binary.LittleEndian.Uint32(sb[12:16]))),
		PromotedLayers:   int(int32(binary.LittleEndian.Uint32(sb[16:20]))),
		DirtyPrimitives:  int(int32(binary.LittleEndian.Uint32(sb[20:24]))),
		DirtyParams:      int(int32(binary.LittleEndian.Uint32(sb[24:28]))),
		DamageRectCount:  int(int32(binary.LittleEndian.Uint32(sb[28:32]))),
		ClipTiers: [4]uint16{
			binary.LittleEndian.Uint16(sb[32:34]),
			binary.LittleEndian.Uint16(sb[34:36]),
			binary.LittleEndian.Uint16(sb[36:38]),
			binary.LittleEndian.Uint16(sb[38:40]),
		},
		TileCacheHits:    binary.LittleEndian.Uint32(sb[40:44]),
		TileCacheMisses:  binary.LittleEndian.Uint32(sb[44:48]),
		EarlyZSkipReason: earlyZSkip,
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
	if frameFlags&streamFlagCustomBindingsFull != 0 {
		if err := readPODSlice(src, &off, &dstPlan.CustomBindings); err != nil {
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
