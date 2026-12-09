package proto

import (
	"encoding/binary"
	"errors"
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

// ETCHFRM2 magic, version, and section identifiers (ADR-010: 6 flat binary sections, 0 legacy v1 shims).
const (
	FrameMagic2   = "ETCHFRM2"
	FrameVersion2 = uint32(2)

	SectionCount = 6

	SecHeader        = 0
	SecScenePools    = 1
	SecLayersSpans   = 2
	SecTelemetry     = 3
	SecDevItemToNode = 4
	SecResources     = 5

	frameHeaderBytes       = 72 + SectionCount*16 // 168 bytes
	poolSubheaderPadBytes  = 64                   // 15*uint32 + 4 pad
	layerSubheaderBytes    = 6 * 4                // 24 bytes
	telemetryFixedBytes    = 96                   // fixed Lavender telemetry header + ChannelCount + pad
	channelSampleBytes     = 12
	customBindingBytes     = 16
	layerOpWireBytes       = 80
	spanDescWireBytes      = 48
	dirtyRectWireBytes     = 32
	compositorWireBytes    = 104
	overlayWireBytes       = 96
	anchorWireBytes        = 56
	resourceSubheaderBytes = 12
	atlasPageHeaderBytes   = 44
	imageChunkHeaderBytes  = 32

	FrameReadyBytes = 32
	FrameAckBytes   = 56
)

// FrameFlags2 configure ETCHFRM2 header semantics.
type FrameFlags2 uint32

const (
	FrameFlagOpaque      FrameFlags2 = 1 << 0
	FrameFlagRelease     FrameFlags2 = 1 << 1
	FrameFlagHasDevNodes FrameFlags2 = 1 << 2
	FrameFlagHasRes      FrameFlags2 = 1 << 3
)

var (
	ErrBadMagic2  = errors.New("devhost/proto: invalid ETCHFRM2 magic")
	ErrBadVersion = errors.New("devhost/proto: unsupported ETCHFRM2 version")
	ErrBounds     = errors.New("devhost/proto: section or element bounds exceeded")
)

// SectionEntry locates one flat binary section inside an ETCHFRM2 frame blob.
type SectionEntry struct {
	Offset uint32
	Size   uint32
	Count  uint32
	Flags  uint32
}

// FrameHeader2 is Section 0 of ETCHFRM2.
type FrameHeader2 struct {
	Version      uint32
	Flags        FrameFlags2
	FrameSeq     uint64
	SnapGen      uint64
	TimestampNS  int64
	LayoutWidth  float32
	LayoutHeight float32
	Scale        float32
	ClearColor   [4]float32
	Sections     [SectionCount]SectionEntry
}

// ChannelSample snapshots one live rt.ChannelBank slot for DevTools inspection.
type ChannelSample struct {
	ID     uint32  `json:"id"`
	Kind   uint8   `json:"kind"`
	Active bool    `json:"active"`
	Value  float32 `json:"value"`
}

// FrameTelemetry is Section 3 of ETCHFRM2 carrying Lavender ChannelBank + RDG + GPUScene metrics.
type FrameTelemetry struct {
	ItemCount         uint32          `json:"item_count"`
	ParamCount        uint32          `json:"param_count"`
	TransformCount    uint32          `json:"transform_count"`
	ClipCount         uint32          `json:"clip_count"`
	GlyphRunCount     uint32          `json:"glyph_run_count"`
	ActiveChannels    uint32          `json:"active_channels"`
	ActiveHoverLeases uint32          `json:"active_hover_leases"`
	BufferAgeHits     uint32          `json:"buffer_age_hits"`
	CullMode          uint8           `json:"cull_mode"`
	MemorylessDepth   uint8           `json:"memoryless_depth"`
	RDGMode           uint8           `json:"rdg_mode"`
	PassCount         uint32          `json:"pass_count"`
	TargetCount       uint32          `json:"target_count"`
	Draws             uint32          `json:"draws"`
	Instances         uint32          `json:"instances"`
	ScratchRTBytes    uint64          `json:"scratch_rt_bytes"`
	SnapshotBuildNS   int64           `json:"snapshot_build_ns"`
	SurfaceWidth      float32         `json:"surface_width"`
	SurfaceHeight     float32         `json:"surface_height"`
	BufferAge         uint32          `json:"buffer_age"`
	Channels          []ChannelSample `json:"channels,omitempty"`
}

// AtlasPageDelta carries a full or partial-rect update for one atlas page (Section 5).
type AtlasPageDelta struct {
	Kind      scene.AtlasKind
	BPP       uint8
	FullReset bool
	PageID    atlas.PageID
	W         int
	H         int
	Gen       uint64
	Rect      image.Rectangle
	Stride    int
	Pix       []byte
}

// ImageDelta carries decoded image pixels for gpu.ImageCache sync (Section 5).
type ImageDelta struct {
	ID     uint16
	Format gpu.ImageFormat
	Width  int
	Height int
	Stride int
	Gen    uint64
	Pix    []byte
}

// FrameResources is Section 5 of ETCHFRM2.
type FrameResources struct {
	Pages  []AtlasPageDelta
	Images []ImageDelta
}

// Reset clears resource slices while preserving capacity.
func (r *FrameResources) Reset() {
	r.Pages = r.Pages[:0]
	r.Images = r.Images[:0]
}

// FramePacket is the complete decoded representation of an ETCHFRM2 frame.
// Callers may reuse one FramePacket across frames via DecodeETCHFRM2Into for 0-alloc decode.
type FramePacket struct {
	Header        FrameHeader2
	Scene         scene.GPUScene
	Telemetry     FrameTelemetry
	DevItemToNode []uint64
	Resources     FrameResources
	Release       bool
}

// Reset clears dynamic slices while preserving capacities for zero-alloc reuse.
func (p *FramePacket) Reset() {
	p.Header = FrameHeader2{}
	p.Scene.Reset()
	chans := p.Telemetry.Channels[:0]
	p.Telemetry = FrameTelemetry{Channels: chans}
	p.DevItemToNode = p.DevItemToNode[:0]
	p.Resources.Reset()
	p.Release = false
}

// FrameReady notifies Process A via IPC that an encoded ETCHFRM2 payload is ready.
type FrameReady struct {
	WinID    uint32
	Slot     int32 // >=0: SHM slot index; <0: payload follows inline in MsgFrame
	ByteLen  uint32
	Flags    uint32
	FrameSeq uint64
	SubmitNS int64
}

// AppendFrameReady encodes r cleanly onto dst (32 bytes, 0 allocs with capacity).
func AppendFrameReady(dst []byte, r FrameReady) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, r.WinID)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(r.Slot))
	dst = binary.LittleEndian.AppendUint32(dst, r.ByteLen)
	dst = binary.LittleEndian.AppendUint32(dst, r.Flags)
	dst = binary.LittleEndian.AppendUint64(dst, r.FrameSeq)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(r.SubmitNS))
	return dst
}

// DecodeFrameReady decodes a MsgFrame payload into FrameReady and any inline frame bytes.
func DecodeFrameReady(src []byte) (FrameReady, []byte, error) {
	if len(src) < FrameReadyBytes {
		return FrameReady{}, nil, ErrBadPayload
	}
	r := FrameReady{
		WinID:    binary.LittleEndian.Uint32(src[0:4]),
		Slot:     int32(binary.LittleEndian.Uint32(src[4:8])),
		ByteLen:  binary.LittleEndian.Uint32(src[8:12]),
		Flags:    binary.LittleEndian.Uint32(src[12:16]),
		FrameSeq: binary.LittleEndian.Uint64(src[16:24]),
		SubmitNS: int64(binary.LittleEndian.Uint64(src[24:32])),
	}
	rest := src[FrameReadyBytes:]
	if r.Slot < 0 {
		if uint64(r.ByteLen) > uint64(len(rest)) {
			return FrameReady{}, nil, ErrBadPayload
		}
		return r, rest[:r.ByteLen], nil
	}
	if len(rest) != 0 {
		return FrameReady{}, nil, ErrBadPayload
	}
	return r, nil, nil
}

// FrameAck acknowledges completion of one submitted ETCHFRM2 frame by Process A.
type FrameAck struct {
	WinID           uint32
	CullMode        uint8
	RDGMode         uint8
	MemorylessDepth uint8
	Contended       bool
	FrameSeq        uint64
	HostQueueNS     int64
	HostDecodeNS    int64
	HostRenderNS    int64
	HostPresentNS   int64
	BufferAge       uint32
	ScratchRTBytes  uint32
}

// AppendFrameAck encodes ack cleanly onto dst (56 bytes).
func AppendFrameAck(dst []byte, ack FrameAck) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, ack.WinID)
	dst = append(dst, ack.CullMode, ack.RDGMode, ack.MemorylessDepth, boolToByte(ack.Contended))
	dst = binary.LittleEndian.AppendUint64(dst, ack.FrameSeq)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(ack.HostQueueNS))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(ack.HostDecodeNS))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(ack.HostRenderNS))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(ack.HostPresentNS))
	dst = binary.LittleEndian.AppendUint32(dst, ack.BufferAge)
	dst = binary.LittleEndian.AppendUint32(dst, ack.ScratchRTBytes)
	return dst
}

// DecodeFrameAck decodes a fixed 56-byte MsgFrameAck payload.
func DecodeFrameAck(src []byte) (FrameAck, error) {
	if len(src) != FrameAckBytes {
		return FrameAck{}, ErrBadPayload
	}
	return FrameAck{
		WinID:           binary.LittleEndian.Uint32(src[0:4]),
		CullMode:        src[4],
		RDGMode:         src[5],
		MemorylessDepth: src[6],
		Contended:       src[7] != 0,
		FrameSeq:        binary.LittleEndian.Uint64(src[8:16]),
		HostQueueNS:     int64(binary.LittleEndian.Uint64(src[16:24])),
		HostDecodeNS:    int64(binary.LittleEndian.Uint64(src[24:32])),
		HostRenderNS:    int64(binary.LittleEndian.Uint64(src[32:40])),
		HostPresentNS:   int64(binary.LittleEndian.Uint64(src[40:48])),
		BufferAge:       binary.LittleEndian.Uint32(src[48:52]),
		ScratchRTBytes:  binary.LittleEndian.Uint32(src[52:56]),
	}, nil
}

// AppendETCHFRM2 serializes pkt into ETCHFRM2 format appended to dst.
// When dst has sufficient capacity, encoding performs zero heap allocations.
func AppendETCHFRM2(dst []byte, pkt *FramePacket) []byte {
	if pkt == nil {
		return dst
	}
	base := len(dst)
	dst = growZero(dst, frameHeaderBytes)

	var secs [SectionCount]SectionEntry
	secs[SecHeader] = SectionEntry{Offset: 0, Size: frameHeaderBytes, Count: 1}

	flags := pkt.Header.Flags &^ (FrameFlagRelease | FrameFlagHasDevNodes | FrameFlagHasRes)
	if opaqueRectOnlyCheck(&pkt.Scene) {
		flags |= FrameFlagOpaque
	}
	if pkt.Release {
		flags |= FrameFlagRelease
	}

	// Section 1: GPUScene Pools.
	s1Start := len(dst) - base
	dst = appendScenePools(dst, &pkt.Scene)
	dst = pad8(dst, base)
	secs[SecScenePools] = SectionEntry{
		Offset: uint32(s1Start),
		Size:   uint32(len(dst) - base - s1Start),
		Count:  uint32(len(pkt.Scene.Items)),
	}

	// Section 2: LayerOps / Spans / DirtyRects / CompositorLayers / OverlayLayers / Anchors.
	s2Start := len(dst) - base
	dst = appendLayersSpans(dst, &pkt.Scene)
	dst = pad8(dst, base)
	secs[SecLayersSpans] = SectionEntry{
		Offset: uint32(s2Start),
		Size:   uint32(len(dst) - base - s2Start),
		Count:  uint32(len(pkt.Scene.Spans)),
	}

	// Section 3: ChannelBank / RDG Telemetry.
	s3Start := len(dst) - base
	dst = appendTelemetry(dst, &pkt.Telemetry, &pkt.Scene)
	dst = pad8(dst, base)
	secs[SecTelemetry] = SectionEntry{
		Offset: uint32(s3Start),
		Size:   uint32(len(dst) - base - s3Start),
		Count:  uint32(len(pkt.Telemetry.Channels)),
	}

	// Section 4: DevItemToNode (omitted completely when Release == true or empty).
	if !pkt.Release && len(pkt.DevItemToNode) > 0 {
		flags |= FrameFlagHasDevNodes
		s4Start := len(dst) - base
		for _, id := range pkt.DevItemToNode {
			dst = binary.LittleEndian.AppendUint64(dst, id)
		}
		dst = pad8(dst, base)
		secs[SecDevItemToNode] = SectionEntry{
			Offset: uint32(s4Start),
			Size:   uint32(len(dst) - base - s4Start),
			Count:  uint32(len(pkt.DevItemToNode)),
		}
	}

	// Section 5: Resources (Atlas pages/rects + ImageCache deltas).
	if len(pkt.Resources.Pages) > 0 || len(pkt.Resources.Images) > 0 {
		flags |= FrameFlagHasRes
		s5Start := len(dst) - base
		dst = appendResources(dst, &pkt.Resources)
		dst = pad8(dst, base)
		secs[SecResources] = SectionEntry{
			Offset: uint32(s5Start),
			Size:   uint32(len(dst) - base - s5Start),
			Count:  uint32(len(pkt.Resources.Pages) + len(pkt.Resources.Images)),
		}
	}

	// Patch Header (Section 0) in-place.
	hdr := dst[base : base+frameHeaderBytes]
	copy(hdr[0:8], FrameMagic2)
	binary.LittleEndian.PutUint32(hdr[8:12], FrameVersion2)
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(flags))
	binary.LittleEndian.PutUint64(hdr[16:24], pkt.Header.FrameSeq)
	snapGen := pkt.Header.SnapGen
	if snapGen == 0 {
		snapGen = pkt.Scene.SnapGen
	}
	binary.LittleEndian.PutUint64(hdr[24:32], snapGen)
	binary.LittleEndian.PutUint64(hdr[32:40], uint64(pkt.Header.TimestampNS))
	lw := pkt.Header.LayoutWidth
	if lw == 0 {
		lw = pkt.Scene.LayoutWidth
	}
	lh := pkt.Header.LayoutHeight
	if lh == 0 {
		lh = pkt.Scene.LayoutHeight
	}
	sc := pkt.Header.Scale
	if sc == 0 {
		sc = pkt.Scene.Scale
	}
	binary.LittleEndian.PutUint32(hdr[40:44], math.Float32bits(lw))
	binary.LittleEndian.PutUint32(hdr[44:48], math.Float32bits(lh))
	binary.LittleEndian.PutUint32(hdr[48:52], math.Float32bits(sc))
	for i := range 4 {
		binary.LittleEndian.PutUint32(hdr[52+i*4:56+i*4], math.Float32bits(pkt.Scene.ClearColor[i]))
	}
	binary.LittleEndian.PutUint32(hdr[68:72], 0)
	for i := range SectionCount {
		off := 72 + i*16
		binary.LittleEndian.PutUint32(hdr[off:off+4], secs[i].Offset)
		binary.LittleEndian.PutUint32(hdr[off+4:off+8], secs[i].Size)
		binary.LittleEndian.PutUint32(hdr[off+8:off+12], secs[i].Count)
		binary.LittleEndian.PutUint32(hdr[off+12:off+16], secs[i].Flags)
	}
	return dst
}

// EncodeETCHFRM2 encodes pkt into a freshly allocated ETCHFRM2 byte slice.
func EncodeETCHFRM2(pkt *FramePacket) []byte {
	return AppendETCHFRM2(nil, pkt)
}

// DecodeETCHFRM2 decodes src into a new FramePacket.
func DecodeETCHFRM2(src []byte) (*FramePacket, error) {
	var pkt FramePacket
	if err := DecodeETCHFRM2Into(src, &pkt); err != nil {
		return nil, err
	}
	return &pkt, nil
}

// DecodeETCHFRM2Into decodes an ETCHFRM2 frame blob into dst, reusing slice capacities
// so repeated calls achieve zero heap allocations when dst already fits the frame.
// Decoded resource Pix slices reference src directly; copy if retained past src lifetime.
func DecodeETCHFRM2Into(src []byte, dst *FramePacket) error {
	if dst == nil {
		return ErrBadPayload
	}
	if len(src) < frameHeaderBytes {
		return ErrBadPayload
	}
	if string(src[0:8]) != FrameMagic2 {
		return ErrBadMagic2
	}
	ver := binary.LittleEndian.Uint32(src[8:12])
	if ver != FrameVersion2 {
		return ErrBadVersion
	}

	dst.Reset()
	flags := FrameFlags2(binary.LittleEndian.Uint32(src[12:16]))
	dst.Header.Version = ver
	dst.Header.Flags = flags
	dst.Release = (flags & FrameFlagRelease) != 0
	dst.Header.FrameSeq = binary.LittleEndian.Uint64(src[16:24])
	dst.Header.SnapGen = binary.LittleEndian.Uint64(src[24:32])
	dst.Header.TimestampNS = int64(binary.LittleEndian.Uint64(src[32:40]))
	dst.Header.LayoutWidth = math.Float32frombits(binary.LittleEndian.Uint32(src[40:44]))
	dst.Header.LayoutHeight = math.Float32frombits(binary.LittleEndian.Uint32(src[44:48]))
	dst.Header.Scale = math.Float32frombits(binary.LittleEndian.Uint32(src[48:52]))
	for i := range 4 {
		c := math.Float32frombits(binary.LittleEndian.Uint32(src[52+i*4 : 56+i*4]))
		dst.Header.ClearColor[i] = c
		dst.Scene.ClearColor[i] = c
	}
	dst.Scene.SnapGen = dst.Header.SnapGen
	dst.Scene.LayoutWidth = dst.Header.LayoutWidth
	dst.Scene.LayoutHeight = dst.Header.LayoutHeight
	dst.Scene.Scale = dst.Header.Scale

	total := uint64(len(src))
	var endPrev uint64 = frameHeaderBytes
	for i := range SectionCount {
		off := 72 + i*16
		se := SectionEntry{
			Offset: binary.LittleEndian.Uint32(src[off : off+4]),
			Size:   binary.LittleEndian.Uint32(src[off+4 : off+8]),
			Count:  binary.LittleEndian.Uint32(src[off+8 : off+12]),
			Flags:  binary.LittleEndian.Uint32(src[off+12 : off+16]),
		}
		dst.Header.Sections[i] = se
		if i == SecHeader {
			if se.Offset != 0 || se.Size != frameHeaderBytes {
				return ErrBounds
			}
			continue
		}
		if se.Size == 0 {
			if se.Offset != 0 {
				return ErrBounds
			}
			continue
		}
		secEnd := uint64(se.Offset) + uint64(se.Size)
		if uint64(se.Offset) < endPrev || secEnd > total {
			return ErrBounds
		}
		endPrev = secEnd
	}

	if s1 := dst.Header.Sections[SecScenePools]; s1.Size > 0 {
		if err := decodeScenePools(src[s1.Offset:s1.Offset+s1.Size], &dst.Scene); err != nil {
			return err
		}
	} else {
		return ErrBounds
	}

	if s2 := dst.Header.Sections[SecLayersSpans]; s2.Size > 0 {
		if err := decodeLayersSpans(src[s2.Offset:s2.Offset+s2.Size], &dst.Scene); err != nil {
			return err
		}
	} else {
		return ErrBounds
	}

	if s3 := dst.Header.Sections[SecTelemetry]; s3.Size > 0 {
		if err := decodeTelemetry(src[s3.Offset:s3.Offset+s3.Size], &dst.Telemetry); err != nil {
			return err
		}
	} else {
		return ErrBounds
	}

	if s4 := dst.Header.Sections[SecDevItemToNode]; s4.Size > 0 && !dst.Release {
		sec := src[s4.Offset : s4.Offset+s4.Size]
		cnt := int(s4.Count)
		if cnt < 0 || uint64(cnt)*8 > uint64(len(sec)) {
			return ErrBounds
		}
		dst.DevItemToNode = ensureLen(dst.DevItemToNode, cnt)
		for i := range cnt {
			dst.DevItemToNode[i] = binary.LittleEndian.Uint64(sec[i*8 : i*8+8])
		}
	}

	if s5 := dst.Header.Sections[SecResources]; s5.Size > 0 {
		if err := decodeResources(src[s5.Offset:s5.Offset+s5.Size], &dst.Resources); err != nil {
			return err
		}
	}
	return nil
}

// opaqueRectOnlyCheck reports whether every scene item is an axis-aligned opaque rect without clips/layers.
func opaqueRectOnlyCheck(sc *scene.GPUScene) bool {
	if len(sc.LayerOps) > 0 || len(sc.Clips) > 0 {
		return false
	}
	for i := range sc.Items {
		k, _, _ := scene.UnpackItemKind(sc.Items[i].Kind)
		_, fl := scene.UnpackXFFlags(sc.Items[i].XFFlags)
		if k != scene.KindRect || (fl&scene.FlagOpaqueRect) == 0 {
			return false
		}
	}
	return len(sc.Items) > 0
}

// --- Section 1: GPUScene Pools ---

func appendScenePools(dst []byte, sc *scene.GPUScene) []byte {
	base := len(dst)
	dst = growZero(dst, poolSubheaderPadBytes)
	counts := [15]uint32{
		uint32(len(sc.Items)),
		uint32(len(sc.Bounds)),
		uint32(len(sc.Params)),
		uint32(len(sc.Transforms)),
		uint32(len(sc.Clips)),
		uint32(len(sc.Glyphs)),
		uint32(len(sc.GlyphMetrics)),
		uint32(len(sc.CurveShapes)),
		uint32(len(sc.CurveBands)),
		uint32(len(sc.CurveIndices)),
		uint32(len(sc.CurveSegs)),
		uint32(len(sc.Brushes)),
		uint32(len(sc.GradStops)),
		uint32(len(sc.CustomBindings)),
		uint32(len(sc.Patches)),
	}
	hdr := dst[base : base+poolSubheaderPadBytes]
	for i, c := range counts {
		binary.LittleEndian.PutUint32(hdr[i*4:i*4+4], c)
	}

	dst = appendHostSlice(dst, sc.Items)
	dst = appendHostSlice(dst, sc.Bounds)
	dst = appendHostSlice(dst, sc.Params)
	dst = appendHostSlice(dst, sc.Transforms)
	dst = appendHostSlice(dst, sc.Clips)
	dst = appendHostSlice(dst, sc.Glyphs)
	dst = appendHostSlice(dst, sc.GlyphMetrics)
	dst = appendHostSlice(dst, sc.CurveShapes)
	dst = appendHostSlice(dst, sc.CurveBands)
	dst = appendHostSlice(dst, sc.CurveIndices)
	dst = pad8(dst, base)
	dst = appendHostSlice(dst, sc.CurveSegs)
	dst = appendHostSlice(dst, sc.Brushes)
	dst = appendHostSlice(dst, sc.GradStops)
	for _, cb := range sc.CustomBindings {
		for j := range 4 {
			dst = binary.LittleEndian.AppendUint16(dst, cb.Tex[j])
		}
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(cb.BackdropBlur))
		dst = binary.LittleEndian.AppendUint32(dst, cb.Flags)
	}
	dst = appendHostSlice(dst, sc.Patches)
	return dst
}

func decodeScenePools(sec []byte, sc *scene.GPUScene) error {
	if len(sec) < poolSubheaderPadBytes {
		return ErrBounds
	}
	var counts [15]int
	for i := range counts {
		c := binary.LittleEndian.Uint32(sec[i*4 : i*4+4])
		if c > maxPayloadBytes {
			return ErrBounds
		}
		counts[i] = int(c)
	}
	off := poolSubheaderPadBytes
	if !decodeHostSlice(sec, &off, counts[0], &sc.Items) ||
		!decodeHostSlice(sec, &off, counts[1], &sc.Bounds) ||
		!decodeHostSlice(sec, &off, counts[2], &sc.Params) ||
		!decodeHostSlice(sec, &off, counts[3], &sc.Transforms) ||
		!decodeHostSlice(sec, &off, counts[4], &sc.Clips) ||
		!decodeHostSlice(sec, &off, counts[5], &sc.Glyphs) ||
		!decodeHostSlice(sec, &off, counts[6], &sc.GlyphMetrics) ||
		!decodeHostSlice(sec, &off, counts[7], &sc.CurveShapes) ||
		!decodeHostSlice(sec, &off, counts[8], &sc.CurveBands) ||
		!decodeHostSlice(sec, &off, counts[9], &sc.CurveIndices) {
		return ErrBounds
	}
	off = (off + 7) &^ 7
	if off > len(sec) {
		return ErrBounds
	}
	if !decodeHostSlice(sec, &off, counts[10], &sc.CurveSegs) ||
		!decodeHostSlice(sec, &off, counts[11], &sc.Brushes) ||
		!decodeHostSlice(sec, &off, counts[12], &sc.GradStops) {
		return ErrBounds
	}
	cbBytes := uint64(counts[13]) * customBindingBytes
	if uint64(off)+cbBytes > uint64(len(sec)) {
		return ErrBounds
	}
	sc.CustomBindings = ensureLen(sc.CustomBindings, counts[13])
	for i := range counts[13] {
		b := sec[off : off+customBindingBytes]
		off += customBindingBytes
		sc.CustomBindings[i] = scene.CustomTexBinding{
			Tex: [4]uint16{
				binary.LittleEndian.Uint16(b[0:2]),
				binary.LittleEndian.Uint16(b[2:4]),
				binary.LittleEndian.Uint16(b[4:6]),
				binary.LittleEndian.Uint16(b[6:8]),
			},
			BackdropBlur: math.Float32frombits(binary.LittleEndian.Uint32(b[8:12])),
			Flags:        binary.LittleEndian.Uint32(b[12:16]),
		}
	}
	if !decodeHostSlice(sec, &off, counts[14], &sc.Patches) {
		return ErrBounds
	}
	return nil
}

// --- Section 2: LayerOps / Spans / DirtyRects / CompositorLayers / OverlayLayers / Anchors ---

func appendLayersSpans(dst []byte, sc *scene.GPUScene) []byte {
	base := len(dst)
	dst = growZero(dst, layerSubheaderBytes)
	hdr := dst[base : base+layerSubheaderBytes]
	binary.LittleEndian.PutUint32(hdr[0:4], uint32(len(sc.LayerOps)))
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(len(sc.Spans)))
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(sc.DirtyRects)))
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(sc.CompositorLayers)))
	binary.LittleEndian.PutUint32(hdr[16:20], uint32(len(sc.OverlayLayers)))
	binary.LittleEndian.PutUint32(hdr[20:24], uint32(len(sc.Anchors)))

	for _, op := range sc.LayerOps {
		dst = append(dst, byte(op.Kind), byte(op.Blend), byte(op.Mask), boolToByte(op.ExportOnly))
		dst = binary.LittleEndian.AppendUint16(dst, op.ExportID)
		dst = binary.LittleEndian.AppendUint16(dst, op.EffectPad)
		dst = binary.LittleEndian.AppendUint32(dst, op.SpanIdx)
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(op.Opacity))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(op.BlurRadius))
		for i := range 4 {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(op.ColorFilter[i]))
		}
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(op.ProgDir[0]))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(op.ProgDir[1]))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(op.ProgStartFrac))
		dst = appendRectF(dst, op.Bounds)
	}
	for _, sp := range sc.Spans {
		dst = binary.LittleEndian.AppendUint32(dst, sp.FirstItem)
		dst = binary.LittleEndian.AppendUint32(dst, sp.ItemCount)
		dst = binary.LittleEndian.AppendUint32(dst, uint32(sp.LayerOpIdx))
		dst = append(dst, boolToByte(sp.DepthBiasPassA), 0, 0, 0)
		dst = appendRectF(dst, sp.Bounds)
	}
	for _, r := range sc.DirtyRects {
		dst = appendRectF(dst, r)
	}
	for _, cl := range sc.CompositorLayers {
		dst = binary.LittleEndian.AppendUint32(dst, cl.ID)
		dst = append(dst, byte(cl.Kind), 0, 0, 0)
		dst = binary.LittleEndian.AppendUint32(dst, uint32(cl.Flags))
		dst = binary.LittleEndian.AppendUint32(dst, uint32(cl.ZOrder))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(cl.Opacity))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(cl.ClipRadius))
		dst = binary.LittleEndian.AppendUint16(dst, cl.Material)
		dst = append(dst, 0, 0, 0, 0, 0, 0)
		dst = binary.LittleEndian.AppendUint64(dst, uint64(cl.Handle))
		dst = appendRectF(dst, cl.Rect)
		dst = appendRectF(dst, cl.Clip)
	}
	for _, ol := range sc.OverlayLayers {
		dst = binary.LittleEndian.AppendUint32(dst, ol.ID)
		dst = binary.LittleEndian.AppendUint32(dst, uint32(ol.ZOrder))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(ol.Opacity))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(ol.ClipRadius))
		dst = binary.LittleEndian.AppendUint32(dst, ol.Flags)
		dst = binary.LittleEndian.AppendUint32(dst, 0)
		dst = binary.LittleEndian.AppendUint64(dst, uint64(ol.Handle))
		dst = appendRectF(dst, ol.Rect)
		dst = appendRectF(dst, ol.Clip)
	}
	for _, an := range sc.Anchors {
		dst = binary.LittleEndian.AppendUint64(dst, an.NodeID)
		dst = binary.LittleEndian.AppendUint16(dst, an.XFIdx)
		dst = append(dst, boolToByte(an.Visible), 0)
		dst = binary.LittleEndian.AppendUint32(dst, uint32(an.ClipIdx))
		dst = appendRectF(dst, an.LocalRect)
		dst = binary.LittleEndian.AppendUint32(dst, uint32(an.ZOrder))
		dst = binary.LittleEndian.AppendUint32(dst, 0)
	}
	return dst
}

func decodeLayersSpans(sec []byte, sc *scene.GPUScene) error {
	if len(sec) < layerSubheaderBytes {
		return ErrBounds
	}
	cOps := int(binary.LittleEndian.Uint32(sec[0:4]))
	cSpans := int(binary.LittleEndian.Uint32(sec[4:8]))
	cDirty := int(binary.LittleEndian.Uint32(sec[8:12]))
	cComp := int(binary.LittleEndian.Uint32(sec[12:16]))
	cOver := int(binary.LittleEndian.Uint32(sec[16:20]))
	cAnch := int(binary.LittleEndian.Uint32(sec[20:24]))

	need := uint64(layerSubheaderBytes) +
		uint64(cOps)*layerOpWireBytes +
		uint64(cSpans)*spanDescWireBytes +
		uint64(cDirty)*dirtyRectWireBytes +
		uint64(cComp)*compositorWireBytes +
		uint64(cOver)*overlayWireBytes +
		uint64(cAnch)*anchorWireBytes
	if need > uint64(len(sec)) {
		return ErrBounds
	}
	off := layerSubheaderBytes

	sc.LayerOps = ensureLen(sc.LayerOps, cOps)
	for i := range cOps {
		b := sec[off : off+layerOpWireBytes]
		off += layerOpWireBytes
		sc.LayerOps[i] = scene.LayerOp{
			Kind:       scene.LayerOpKind(b[0]),
			Blend:      scene.BlendMode(b[1]),
			Mask:       scene.MaskMode(b[2]),
			ExportOnly: b[3] != 0,
			ExportID:   binary.LittleEndian.Uint16(b[4:6]),
			EffectPad:  binary.LittleEndian.Uint16(b[6:8]),
			SpanIdx:    binary.LittleEndian.Uint32(b[8:12]),
			Opacity:    math.Float32frombits(binary.LittleEndian.Uint32(b[12:16])),
			BlurRadius: math.Float32frombits(binary.LittleEndian.Uint32(b[16:20])),
			ColorFilter: [4]float32{
				math.Float32frombits(binary.LittleEndian.Uint32(b[20:24])),
				math.Float32frombits(binary.LittleEndian.Uint32(b[24:28])),
				math.Float32frombits(binary.LittleEndian.Uint32(b[28:32])),
				math.Float32frombits(binary.LittleEndian.Uint32(b[32:36])),
			},
			ProgDir: [2]float32{
				math.Float32frombits(binary.LittleEndian.Uint32(b[36:40])),
				math.Float32frombits(binary.LittleEndian.Uint32(b[40:44])),
			},
			ProgStartFrac: math.Float32frombits(binary.LittleEndian.Uint32(b[44:48])),
			Bounds:        readRectF(b[48:80]),
		}
	}

	sc.Spans = ensureLen(sc.Spans, cSpans)
	for i := range cSpans {
		b := sec[off : off+spanDescWireBytes]
		off += spanDescWireBytes
		sc.Spans[i] = scene.SpanDesc{
			FirstItem:      binary.LittleEndian.Uint32(b[0:4]),
			ItemCount:      binary.LittleEndian.Uint32(b[4:8]),
			LayerOpIdx:     int32(binary.LittleEndian.Uint32(b[8:12])),
			DepthBiasPassA: b[12] != 0,
			Bounds:         readRectF(b[16:48]),
		}
	}

	sc.DirtyRects = ensureLen(sc.DirtyRects, cDirty)
	for i := range cDirty {
		sc.DirtyRects[i] = readRectF(sec[off : off+dirtyRectWireBytes])
		off += dirtyRectWireBytes
	}

	sc.CompositorLayers = ensureLen(sc.CompositorLayers, cComp)
	for i := range cComp {
		b := sec[off : off+compositorWireBytes]
		off += compositorWireBytes
		sc.CompositorLayers[i] = driver.CompositorLayer{
			ID:         binary.LittleEndian.Uint32(b[0:4]),
			Kind:       driver.CompositorLayerKind(b[4]),
			Flags:      driver.CompositorLayerFlags(binary.LittleEndian.Uint32(b[8:12])),
			ZOrder:     int32(binary.LittleEndian.Uint32(b[12:16])),
			Opacity:    math.Float32frombits(binary.LittleEndian.Uint32(b[16:20])),
			ClipRadius: math.Float32frombits(binary.LittleEndian.Uint32(b[20:24])),
			Material:   binary.LittleEndian.Uint16(b[24:26]),
			Handle:     uintptr(binary.LittleEndian.Uint64(b[32:40])),
			Rect:       readRectF(b[40:72]),
			Clip:       readRectF(b[72:104]),
		}
	}

	sc.OverlayLayers = ensureLen(sc.OverlayLayers, cOver)
	for i := range cOver {
		b := sec[off : off+overlayWireBytes]
		off += overlayWireBytes
		sc.OverlayLayers[i] = scene.OverlayLayer{
			ID:         binary.LittleEndian.Uint32(b[0:4]),
			ZOrder:     int32(binary.LittleEndian.Uint32(b[4:8])),
			Opacity:    math.Float32frombits(binary.LittleEndian.Uint32(b[8:12])),
			ClipRadius: math.Float32frombits(binary.LittleEndian.Uint32(b[12:16])),
			Flags:      binary.LittleEndian.Uint32(b[16:20]),
			Handle:     uintptr(binary.LittleEndian.Uint64(b[24:32])),
			Rect:       readRectF(b[32:64]),
			Clip:       readRectF(b[64:96]),
		}
	}

	sc.Anchors = ensureLen(sc.Anchors, cAnch)
	for i := range cAnch {
		b := sec[off : off+anchorWireBytes]
		off += anchorWireBytes
		sc.Anchors[i] = scene.AnchorDesc{
			NodeID:    binary.LittleEndian.Uint64(b[0:8]),
			XFIdx:     binary.LittleEndian.Uint16(b[8:10]),
			Visible:   b[10] != 0,
			ClipIdx:   int32(binary.LittleEndian.Uint32(b[12:16])),
			LocalRect: readRectF(b[16:48]),
			ZOrder:    int32(binary.LittleEndian.Uint32(b[48:52])),
		}
	}
	return nil
}

// --- Section 3: ChannelBank / RDG Telemetry ---

func appendTelemetry(dst []byte, t *FrameTelemetry, sc *scene.GPUScene) []byte {
	itemCnt := t.ItemCount
	if itemCnt == 0 {
		itemCnt = uint32(len(sc.Items))
	}
	paramCnt := t.ParamCount
	if paramCnt == 0 {
		paramCnt = uint32(len(sc.Params))
	}
	xfCnt := t.TransformCount
	if xfCnt == 0 {
		xfCnt = uint32(len(sc.Transforms))
	}
	clipCnt := t.ClipCount
	if clipCnt == 0 {
		clipCnt = uint32(len(sc.Clips))
	}

	base := len(dst)
	dst = growZero(dst, telemetryFixedBytes)
	b := dst[base : base+telemetryFixedBytes]
	binary.LittleEndian.PutUint32(b[0:4], itemCnt)
	binary.LittleEndian.PutUint32(b[4:8], paramCnt)
	binary.LittleEndian.PutUint32(b[8:12], xfCnt)
	binary.LittleEndian.PutUint32(b[12:16], clipCnt)
	binary.LittleEndian.PutUint32(b[16:20], t.GlyphRunCount)
	binary.LittleEndian.PutUint32(b[20:24], t.ActiveChannels)
	binary.LittleEndian.PutUint32(b[24:28], t.ActiveHoverLeases)
	binary.LittleEndian.PutUint32(b[28:32], t.BufferAgeHits)
	b[32] = t.CullMode
	b[33] = t.MemorylessDepth
	b[34] = t.RDGMode
	b[35] = 0
	binary.LittleEndian.PutUint32(b[36:40], t.PassCount)
	binary.LittleEndian.PutUint32(b[40:44], t.TargetCount)
	binary.LittleEndian.PutUint32(b[44:48], t.Draws)
	binary.LittleEndian.PutUint32(b[48:52], t.Instances)
	binary.LittleEndian.PutUint32(b[52:56], t.BufferAge)
	binary.LittleEndian.PutUint64(b[56:64], t.ScratchRTBytes)
	binary.LittleEndian.PutUint64(b[64:72], uint64(t.SnapshotBuildNS))
	binary.LittleEndian.PutUint32(b[72:76], math.Float32bits(t.SurfaceWidth))
	binary.LittleEndian.PutUint32(b[76:80], math.Float32bits(t.SurfaceHeight))
	binary.LittleEndian.PutUint32(b[80:84], uint32(len(t.Channels)))
	binary.LittleEndian.PutUint32(b[84:88], 0)
	binary.LittleEndian.PutUint64(b[88:96], 0)

	for _, ch := range t.Channels {
		dst = binary.LittleEndian.AppendUint32(dst, ch.ID)
		dst = append(dst, ch.Kind, boolToByte(ch.Active), 0, 0)
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(ch.Value))
	}
	return dst
}

func decodeTelemetry(sec []byte, t *FrameTelemetry) error {
	if len(sec) < telemetryFixedBytes {
		return ErrBounds
	}
	t.ItemCount = binary.LittleEndian.Uint32(sec[0:4])
	t.ParamCount = binary.LittleEndian.Uint32(sec[4:8])
	t.TransformCount = binary.LittleEndian.Uint32(sec[8:12])
	t.ClipCount = binary.LittleEndian.Uint32(sec[12:16])
	t.GlyphRunCount = binary.LittleEndian.Uint32(sec[16:20])
	t.ActiveChannels = binary.LittleEndian.Uint32(sec[20:24])
	t.ActiveHoverLeases = binary.LittleEndian.Uint32(sec[24:28])
	t.BufferAgeHits = binary.LittleEndian.Uint32(sec[28:32])
	t.CullMode = sec[32]
	t.MemorylessDepth = sec[33]
	t.RDGMode = sec[34]
	t.PassCount = binary.LittleEndian.Uint32(sec[36:40])
	t.TargetCount = binary.LittleEndian.Uint32(sec[40:44])
	t.Draws = binary.LittleEndian.Uint32(sec[44:48])
	t.Instances = binary.LittleEndian.Uint32(sec[48:52])
	t.BufferAge = binary.LittleEndian.Uint32(sec[52:56])
	t.ScratchRTBytes = binary.LittleEndian.Uint64(sec[56:64])
	t.SnapshotBuildNS = int64(binary.LittleEndian.Uint64(sec[64:72]))
	t.SurfaceWidth = math.Float32frombits(binary.LittleEndian.Uint32(sec[72:76]))
	t.SurfaceHeight = math.Float32frombits(binary.LittleEndian.Uint32(sec[76:80]))
	nChans := int(binary.LittleEndian.Uint32(sec[80:84]))
	if uint64(telemetryFixedBytes)+uint64(nChans)*channelSampleBytes > uint64(len(sec)) {
		return ErrBounds
	}
	t.Channels = ensureLen(t.Channels, nChans)
	off := telemetryFixedBytes
	for i := range nChans {
		b := sec[off : off+channelSampleBytes]
		off += channelSampleBytes
		t.Channels[i] = ChannelSample{
			ID:     binary.LittleEndian.Uint32(b[0:4]),
			Kind:   b[4],
			Active: b[5] != 0,
			Value:  math.Float32frombits(binary.LittleEndian.Uint32(b[8:12])),
		}
	}
	return nil
}

// --- Section 5: Resources (Atlas Pages + ImageCache Deltas) ---

func appendResources(dst []byte, res *FrameResources) []byte {
	base := len(dst)
	dst = growZero(dst, resourceSubheaderBytes)
	hdr := dst[base : base+resourceSubheaderBytes]
	binary.LittleEndian.PutUint32(hdr[0:4], uint32(len(res.Pages)))
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(len(res.Images)))
	binary.LittleEndian.PutUint32(hdr[8:12], 0)

	for _, pg := range res.Pages {
		pBase := len(dst)
		dst = growZero(dst, atlasPageHeaderBytes)
		b := dst[pBase : pBase+atlasPageHeaderBytes]
		b[0] = byte(pg.Kind)
		b[1] = pg.BPP
		b[2] = boolToByte(pg.FullReset)
		b[3] = 0
		binary.LittleEndian.PutUint16(b[4:6], uint16(pg.PageID))
		binary.LittleEndian.PutUint16(b[6:8], 0)
		binary.LittleEndian.PutUint32(b[8:12], uint32(pg.W))
		binary.LittleEndian.PutUint32(b[12:16], uint32(pg.H))
		binary.LittleEndian.PutUint64(b[16:24], pg.Gen)
		binary.LittleEndian.PutUint32(b[24:28], uint32(int32(pg.Rect.Min.X)))
		binary.LittleEndian.PutUint32(b[28:32], uint32(int32(pg.Rect.Min.Y)))
		binary.LittleEndian.PutUint32(b[32:36], uint32(int32(pg.Rect.Max.X)))
		binary.LittleEndian.PutUint32(b[36:40], uint32(int32(pg.Rect.Max.Y)))
		binary.LittleEndian.PutUint32(b[40:44], uint32(pg.Stride))
		dst = binary.LittleEndian.AppendUint32(dst, uint32(len(pg.Pix)))
		dst = append(dst, pg.Pix...)
	}

	for _, im := range res.Images {
		iBase := len(dst)
		dst = growZero(dst, imageChunkHeaderBytes)
		b := dst[iBase : iBase+imageChunkHeaderBytes]
		binary.LittleEndian.PutUint16(b[0:2], im.ID)
		b[2] = byte(im.Format)
		b[3] = 0
		binary.LittleEndian.PutUint32(b[4:8], uint32(im.Width))
		binary.LittleEndian.PutUint32(b[8:12], uint32(im.Height))
		binary.LittleEndian.PutUint32(b[12:16], uint32(im.Stride))
		binary.LittleEndian.PutUint64(b[16:24], im.Gen)
		binary.LittleEndian.PutUint32(b[24:28], uint32(len(im.Pix)))
		binary.LittleEndian.PutUint32(b[28:32], 0)
		dst = append(dst, im.Pix...)
	}
	return dst
}

func decodeResources(sec []byte, res *FrameResources) error {
	if len(sec) < resourceSubheaderBytes {
		return ErrBounds
	}
	nPages := int(binary.LittleEndian.Uint32(sec[0:4]))
	nImages := int(binary.LittleEndian.Uint32(sec[4:8]))
	off := resourceSubheaderBytes

	if uint64(off)+uint64(nPages)*uint64(atlasPageHeaderBytes+4) > uint64(len(sec)) {
		return ErrBounds
	}
	res.Pages = ensureLen(res.Pages, nPages)
	for i := range nPages {
		if off+atlasPageHeaderBytes+4 > len(sec) {
			return ErrBounds
		}
		b := sec[off : off+atlasPageHeaderBytes]
		off += atlasPageHeaderBytes
		pixLen := int(binary.LittleEndian.Uint32(sec[off : off+4]))
		off += 4
		if pixLen < 0 || uint64(off)+uint64(pixLen) > uint64(len(sec)) {
			return ErrBounds
		}
		pix := sec[off : off+pixLen]
		off += pixLen
		res.Pages[i] = AtlasPageDelta{
			Kind:      scene.AtlasKind(b[0]),
			BPP:       b[1],
			FullReset: b[2] != 0,
			PageID:    atlas.PageID(binary.LittleEndian.Uint16(b[4:6])),
			W:         int(binary.LittleEndian.Uint32(b[8:12])),
			H:         int(binary.LittleEndian.Uint32(b[12:16])),
			Gen:       binary.LittleEndian.Uint64(b[16:24]),
			Rect: image.Rectangle{
				Min: image.Pt(int(int32(binary.LittleEndian.Uint32(b[24:28]))), int(int32(binary.LittleEndian.Uint32(b[28:32])))),
				Max: image.Pt(int(int32(binary.LittleEndian.Uint32(b[32:36]))), int(int32(binary.LittleEndian.Uint32(b[36:40])))),
			},
			Stride: int(binary.LittleEndian.Uint32(b[40:44])),
			Pix:    pix,
		}
	}

	if uint64(off)+uint64(nImages)*uint64(imageChunkHeaderBytes) > uint64(len(sec)) {
		return ErrBounds
	}
	res.Images = ensureLen(res.Images, nImages)
	for i := range nImages {
		if off+imageChunkHeaderBytes > len(sec) {
			return ErrBounds
		}
		b := sec[off : off+imageChunkHeaderBytes]
		off += imageChunkHeaderBytes
		pixLen := int(binary.LittleEndian.Uint32(b[24:28]))
		if pixLen < 0 || uint64(off)+uint64(pixLen) > uint64(len(sec)) {
			return ErrBounds
		}
		pix := sec[off : off+pixLen]
		off += pixLen
		res.Images[i] = ImageDelta{
			ID:     binary.LittleEndian.Uint16(b[0:2]),
			Format: gpu.ImageFormat(b[2]),
			Width:  int(binary.LittleEndian.Uint32(b[4:8])),
			Height: int(binary.LittleEndian.Uint32(b[8:12])),
			Stride: int(binary.LittleEndian.Uint32(b[12:16])),
			Gen:    binary.LittleEndian.Uint64(b[16:24]),
			Pix:    pix,
		}
	}
	return nil
}

// ApplyResources applies decoded atlas page deltas into dst gpu.Resources using PagedAtlas mirror primitives.
func ApplyResources(dst gpu.Resources, rf FrameResources) {
	for _, pg := range rf.Pages {
		pa := dst.AtlasFor(pg.Kind)
		if pa == nil {
			continue
		}
		if pg.FullReset || pa.Page(pg.PageID) == nil {
			pa.EnsurePageSnapshot(pg.PageID, pg.W, pg.H, int(pg.BPP), pg.Gen)
		}
		if len(pg.Pix) > 0 && !pg.Rect.Empty() {
			pa.ApplyRect(pg.PageID, pg.Gen, pg.Rect, pg.Pix, pg.Stride)
		}
	}
}

// PickHit describes the result of picking a scene item/node at surface coordinates (wx, wy).
type PickHit struct {
	Hit       bool    `json:"hit"`
	ItemIdx   int     `json:"item_idx"`
	NodeID    uint64  `json:"node_id"`
	Kind      uint8   `json:"kind"`
	Transform uint16  `json:"transform"`
	LocalX    float32 `json:"local_x"`
	LocalY    float32 `json:"local_y"`
}

// PickSceneNode resolves the topmost visible primitive at DIP (wx, wy), unprojecting through
// TransformGPU (supporting 2D pan/scale and 3D perspective) and checking analytical ClipNode chains.
func PickSceneNode(sc *scene.GPUScene, itemToNode []uint64, wx, wy float32) PickHit {
	if sc == nil || len(sc.Items) == 0 {
		return PickHit{}
	}
	for i := len(sc.Items) - 1; i >= 0; i-- {
		it := sc.Items[i]
		xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
		lx, ly := wx, wy
		if int(xfIdx) < len(sc.Transforms) {
			t := sc.Transforms[xfIdx]
			if t.FrontFacing == 0 {
				continue
			}
			var ok bool
			lx, ly, ok = scene.UnprojectPoint(t, wx, wy)
			if !ok {
				continue
			}
		}
		if !hitLocalItem(it, lx, ly) {
			continue
		}
		if !pointInClipChain(sc, it.ClipIdx, wx, wy) {
			continue
		}
		var nid uint64
		if i < len(itemToNode) {
			nid = itemToNode[i]
		}
		kind, _, _ := scene.UnpackItemKind(it.Kind)
		return PickHit{
			Hit:       true,
			ItemIdx:   i,
			NodeID:    nid,
			Kind:      uint8(kind),
			Transform: xfIdx,
			LocalX:    lx,
			LocalY:    ly,
		}
	}
	return PickHit{}
}

func hitLocalItem(it scene.Item, lx, ly float32) bool {
	if it.Geom[2] <= 0 || it.Geom[3] <= 0 {
		return false
	}
	return lx >= it.Geom[0] && lx <= it.Geom[0]+it.Geom[2] &&
		ly >= it.Geom[1] && ly <= it.Geom[1]+it.Geom[3]
}

func pointInClipChain(sc *scene.GPUScene, clipIdx int32, wx, wy float32) bool {
	for step := 0; clipIdx >= 0 && int(clipIdx) < len(sc.Clips) && step < 128; step++ {
		c := sc.Clips[clipIdx]
		lx, ly := wx, wy
		if int(c.XFIdx) < len(sc.Transforms) {
			var ok bool
			lx, ly, ok = scene.UnprojectPoint(sc.Transforms[c.XFIdx], wx, wy)
			if !ok {
				return false
			}
		}
		if lx < c.Rect[0] || lx > c.Rect[0]+c.Rect[2] || ly < c.Rect[1] || ly > c.Rect[1]+c.Rect[3] {
			return false
		}
		clipIdx = c.ParentIdx
	}
	return true
}

// --- Low-level slice helpers ---

func appendHostSlice[T any](dst []byte, s []T) []byte {
	if len(s) == 0 {
		return dst
	}
	var zero T
	n := len(s) * int(unsafe.Sizeof(zero))
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), n)
	return append(dst, raw...)
}

func decodeHostSlice[T any](src []byte, off *int, count int, dst *[]T) bool {
	if count == 0 {
		*dst = (*dst)[:0]
		return true
	}
	var zero T
	sz := int(unsafe.Sizeof(zero))
	byteLen := uint64(count) * uint64(sz)
	if uint64(*off)+byteLen > uint64(len(src)) {
		return false
	}
	*dst = ensureLen(*dst, count)
	outRaw := unsafe.Slice((*byte)(unsafe.Pointer(&(*dst)[0])), int(byteLen))
	copy(outRaw, src[*off:*off+int(byteLen)])
	*off += int(byteLen)
	return true
}

func ensureLen[T any](s []T, n int) []T {
	if n == 0 {
		return s[:0]
	}
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

func growZero(dst []byte, n int) []byte {
	start := len(dst)
	if cap(dst)-start >= n {
		dst = dst[:start+n]
		clear(dst[start:])
		return dst
	}
	return append(dst, make([]byte, n)...)
}

func pad8(dst []byte, base int) []byte {
	rem := (len(dst) - base) & 7
	if rem == 0 {
		return dst
	}
	for range 8 - rem {
		dst = append(dst, 0)
	}
	return dst
}

func appendRectF(dst []byte, r geom.RectF) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(r.X))
	dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(r.Y))
	dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(r.W))
	dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(r.H))
	return dst
}

func readRectF(b []byte) geom.RectF {
	return geom.RectF{
		X: math.Float64frombits(binary.LittleEndian.Uint64(b[0:8])),
		Y: math.Float64frombits(binary.LittleEndian.Uint64(b[8:16])),
		W: math.Float64frombits(binary.LittleEndian.Uint64(b[16:24])),
		H: math.Float64frombits(binary.LittleEndian.Uint64(b[24:32])),
	}
}
