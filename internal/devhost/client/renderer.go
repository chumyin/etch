package client

import (
	"image"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
)

// SendFrameAsync encodes pkt as ETCHFRM2 into the double-buffered SHM ring (or inline MsgFrame
// fallback when SHM is unavailable or frame size exceeds slotSize), registers an acknowledgment
// waiter for its sequence number, and notifies Process A.
func (b *Backend) SendFrameAsync(winID uint32, pkt *proto.FramePacket) (uint64, error) {
	if b == nil || b.closed.Load() {
		return 0, errClosed
	}
	if pkt == nil {
		return 0, proto.ErrBadPayload
	}
	if winID == 0 {
		winID = b.activeWinID.Load()
		if winID == 0 {
			winID = 1
		}
	}

	b.frameMu.Lock()
	defer b.frameMu.Unlock()

	if pkt.Header.FrameSeq == 0 {
		pkt.Header.FrameSeq = b.nextFrameSeq.Add(1)
	}
	seq := pkt.Header.FrameSeq
	b.frameScratch = proto.AppendETCHFRM2(b.frameScratch[:0], pkt)
	payloadLen := len(b.frameScratch)

	ackCh := make(chan proto.FrameAck, 1)
	b.frameAckMu.Lock()
	if b.frameAckWait == nil {
		b.frameAckWait = make(map[uint64]chan proto.FrameAck)
	}
	b.frameAckWait[seq] = ackCh
	b.frameAckMu.Unlock()
	b.inFlight.Add(1)

	slotIdx := int32(-1)
	b.shmMu.RLock()
	shm := b.shm
	if shm != nil {
		candidate := int(seq & 1)
		slotBuf := shm.SlotBytes(candidate)
		if payloadLen <= len(slotBuf) {
			copy(slotBuf[:payloadLen], b.frameScratch)
			slotIdx = int32(candidate)
		}
	}
	b.shmMu.RUnlock()

	ready := proto.FrameReady{
		WinID:    winID,
		Slot:     slotIdx,
		ByteLen:  uint32(payloadLen),
		Flags:    uint32(pkt.Header.Flags),
		FrameSeq: seq,
		SubmitNS: int64(driver.MonotonicNow()),
	}

	b.sendMu.Lock()
	var werr error
	if b.writer == nil {
		werr = errClosed
	} else {
		b.writeScratch = proto.AppendFrameReady(b.writeScratch[:0], ready)
		if slotIdx < 0 {
			b.writeScratch = append(b.writeScratch, b.frameScratch...)
		}
		werr = b.writer.WriteFrame(proto.MsgFrame, b.writeScratch)
	}
	b.sendMu.Unlock()

	if werr != nil {
		b.frameAckMu.Lock()
		_, hadWaiter := b.frameAckWait[seq]
		delete(b.frameAckWait, seq)
		b.frameAckMu.Unlock()
		if hadWaiter {
			b.inFlight.Add(-1)
		}
		b.fireReadyWake()
		return 0, werr
	}
	return seq, nil
}

// AwaitFrameAck blocks until Process A acknowledges frame seq, the timeout expires, or the host disconnects.
func (b *Backend) AwaitFrameAck(seq uint64, timeout time.Duration) (proto.FrameAck, error) {
	if b == nil || seq == 0 {
		return proto.FrameAck{}, errClosed
	}
	b.frameAckMu.Lock()
	ch := b.frameAckWait[seq]
	b.frameAckMu.Unlock()
	if ch == nil {
		return proto.FrameAck{}, nil
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case ack, ok := <-ch:
		if !ok {
			return proto.FrameAck{}, errClosed
		}
		return ack, nil
	case <-b.quitCh:
		return proto.FrameAck{}, errClosed
	case <-t.C:
		b.frameAckMu.Lock()
		delete(b.frameAckWait, seq)
		b.frameAckMu.Unlock()
		return proto.FrameAck{}, errClosed
	}
}

// SubmitFrame encodes and transfers pkt via SHM/IPC and waits for Process A's FrameAck.
func (b *Backend) SubmitFrame(winID uint32, pkt *proto.FramePacket) (proto.FrameAck, error) {
	seq, err := b.SendFrameAsync(winID, pkt)
	if err != nil {
		return proto.FrameAck{}, err
	}
	return b.AwaitFrameAck(seq, 3*time.Second)
}

type sentPageKey struct {
	kind scene.AtlasKind
	page atlas.PageID
}

type sentPageState struct {
	gen uint64
	ver uint64
}

// RemoteRenderer implements gpu.Renderer by streaming ETCHFRM2 frames over SHM/IPC to Process A.
type RemoteRenderer struct {
	b     *Backend
	winID uint32

	mu            sync.Mutex
	w             int
	h             int
	scale         float32
	pendingSeq    uint64
	lastAck       proto.FrameAck
	telemetry     proto.FrameTelemetry
	devItemToNode []uint64
	release       bool

	pkt      proto.FramePacket
	sentPage map[sentPageKey]sentPageState
	rectBuf  []image.Rectangle
	scratch  atlas.ChangeScratch
	pixBuf   [][]byte
}

// NewRenderer constructs a RemoteRenderer for host when host is a *remoteWindow (otherwise nil).
func NewRenderer(host driver.RenderHost) *RemoteRenderer {
	rw, _ := host.(*remoteWindow)
	if rw == nil {
		return nil
	}
	return NewWindowRenderer(rw.b, rw.id)
}

// NewActiveRenderer constructs a RemoteRenderer bound to ActiveBackend()'s primary window.
func NewActiveRenderer() *RemoteRenderer {
	b := ActiveBackend()
	if b == nil {
		return nil
	}
	winID := b.activeWinID.Load()
	if winID == 0 {
		winID = 1
	}
	return NewWindowRenderer(b, winID)
}

// NewWindowRenderer constructs a RemoteRenderer bound to (b, winID).
func NewWindowRenderer(b *Backend, winID uint32) *RemoteRenderer {
	w, h, sc := 800, 600, float32(1)
	if b != nil {
		if rw := b.lookupWindow(winID); rw != nil {
			sw, sh, ssc := rw.Size()
			if sw > 0 && sh > 0 {
				w, h = int(sw), int(sh)
			}
			if ssc > 0 {
				sc = float32(ssc)
			}
		}
	}
	return &RemoteRenderer{
		b:        b,
		winID:    winID,
		w:        w,
		h:        h,
		scale:    sc,
		sentPage: make(map[sentPageKey]sentPageState),
	}
}

func (r *RemoteRenderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:            gpu.BackendSoftware,
		PartialDamage:      true,
		BackdropBlur:       true,
		MaxMemorylessDepth: gpu.DefaultMaxMemorylessDepth,
		MaxTextureSize:     4096,
		MaxInFlight:        2,
	}
}

func (r *RemoteRenderer) Resize(width, height int, scale float32) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if width > 0 {
		r.w = width
	}
	if height > 0 {
		r.h = height
	}
	if scale > 0 {
		r.scale = scale
	}
	return nil
}

func (r *RemoteRenderer) BufferAge() uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastAck.BufferAge
}

// SetTelemetry attaches per-frame ChannelBank / SnapshotBuildNS telemetry for the next Render.
func (r *RemoteRenderer) SetTelemetry(t proto.FrameTelemetry) {
	r.mu.Lock()
	r.telemetry = t
	r.mu.Unlock()
}

// SetDevItemToNode attaches the ItemIdx -> NodeID mapping omitted automatically in release mode.
func (r *RemoteRenderer) SetDevItemToNode(ids []uint64) {
	r.mu.Lock()
	r.devItemToNode = append(r.devItemToNode[:0], ids...)
	r.mu.Unlock()
}

// SetRelease controls whether DevItemToNode (Section 4) is omitted on the wire.
func (r *RemoteRenderer) SetRelease(release bool) {
	r.mu.Lock()
	r.release = release
	r.mu.Unlock()
}

// LastAck returns the most recent FrameAck returned by Process A.
func (r *RemoteRenderer) LastAck() proto.FrameAck {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastAck
}

func (r *RemoteRenderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	if r.b == nil || sc == nil {
		return gpu.FrameStats{}, errClosed
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.pkt.Reset()
	r.pkt.Header.SnapGen = sc.SnapGen
	r.pkt.Header.TimestampNS = int64(driver.MonotonicNow())
	r.pkt.Header.LayoutWidth = sc.LayoutWidth
	if r.pkt.Header.LayoutWidth == 0 {
		r.pkt.Header.LayoutWidth = float32(r.w)
	}
	r.pkt.Header.LayoutHeight = sc.LayoutHeight
	if r.pkt.Header.LayoutHeight == 0 {
		r.pkt.Header.LayoutHeight = float32(r.h)
	}
	r.pkt.Header.Scale = sc.Scale
	if r.pkt.Header.Scale == 0 {
		r.pkt.Header.Scale = r.scale
	}
	r.pkt.Scene = *sc
	r.pkt.Release = r.release
	if !r.release {
		r.pkt.DevItemToNode = append(r.pkt.DevItemToNode[:0], r.devItemToNode...)
	}

	tel := r.telemetry
	tel.ItemCount = uint32(len(sc.Items))
	tel.ParamCount = uint32(len(sc.Params))
	tel.TransformCount = uint32(len(sc.Transforms))
	tel.ClipCount = uint32(len(sc.Clips))
	if plan != nil {
		tel.CullMode = uint8(plan.CullMode)
		tel.RDGMode = uint8(plan.Mode)
		tel.PassCount = uint32(len(plan.Passes))
		tel.TargetCount = uint32(len(plan.Targets))
		tel.ScratchRTBytes = uint64(plan.ScratchBytesUsed)
		if plan.Mode == gpu.RDGLowerTBDRMemoryless {
			tel.MemorylessDepth = 1
		}
	}
	tel.SurfaceWidth = r.pkt.Header.LayoutWidth
	tel.SurfaceHeight = r.pkt.Header.LayoutHeight
	tel.BufferAge = r.lastAck.BufferAge
	if tel.BufferAge > 0 {
		tel.BufferAgeHits++
	}
	r.pkt.Telemetry = tel

	r.collectAtlasDeltas(res)

	seq, err := r.b.SendFrameAsync(r.winID, &r.pkt)
	if err != nil {
		return gpu.FrameStats{}, err
	}
	r.pendingSeq = seq
	return gpu.FrameStats{
		Draws:       max(uint32(len(sc.Spans)), uint32(1)),
		Instances:   uint32(len(sc.Items)),
		DamageRects: uint32(len(sc.DirtyRects)),
		EncodeNS:    int64(driver.MonotonicNow()) - r.pkt.Header.TimestampNS,
		FullDamage:  len(sc.DirtyRects) == 0,
	}, nil
}

// Ready implements gpu.FrameWaiter so rt.Surface throttles ahead-of-present frame
// submission to <= 2 in-flight frames per SHM double buffer.
func (r *RemoteRenderer) Ready(wake func()) bool {
	if r == nil || r.b == nil || r.b.closed.Load() {
		return true
	}
	if r.b.inFlight.Load() < 2 {
		return true
	}
	if wake != nil {
		r.b.readyMu.Lock()
		if r.b.inFlight.Load() < 2 || r.b.closed.Load() {
			r.b.readyMu.Unlock()
			return true
		}
		r.b.readyWake = wake
		r.b.readyMu.Unlock()
	}
	return false
}

func (r *RemoteRenderer) Present() error {
	r.mu.Lock()
	seq := r.pendingSeq
	r.pendingSeq = 0
	r.mu.Unlock()
	if seq == 0 {
		return nil
	}
	ack, err := r.b.AwaitFrameAck(seq, 3*time.Second)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.lastAck = ack
	r.mu.Unlock()
	return nil
}

func (r *RemoteRenderer) SetResidency(tier driver.ResidencyTier) {
	if rw := r.b.lookupWindow(r.winID); rw != nil {
		rw.SetResidency(tier)
	}
}

func (r *RemoteRenderer) Destroy() {}

func (r *RemoteRenderer) collectAtlasDeltas(res gpu.Resources) {
	if res.AtlasLocker != nil {
		res.AtlasLocker.Lock()
		defer res.AtlasLocker.Unlock()
	}
	bufIdx := 0
	kinds := [3]scene.AtlasKind{scene.AtlasMask, scene.AtlasShape, scene.AtlasColor}
	for _, kind := range kinds {
		pa := res.AtlasFor(kind)
		if pa == nil {
			continue
		}
		n := pa.PageCount()
		for i := range n {
			pid := atlas.PageID(i)
			pg := pa.Page(pid)
			if pg == nil || pg.W <= 0 || pg.H <= 0 || len(pg.Pix) == 0 {
				continue
			}
			key := sentPageKey{kind: kind, page: pid}
			st := r.sentPage[key]
			r.rectBuf = r.rectBuf[:0]
			var nextGen, nextVer uint64
			var full bool
			if st.gen == 0 {
				_, nextGen, nextVer, _ = pg.AppendChanges(nil, &r.scratch, 0, 0)
				if nextGen == 0 {
					continue
				}
				r.rectBuf, full = pg.AppendInitialChanges(r.rectBuf[:0], &r.scratch)
			} else {
				r.rectBuf, nextGen, nextVer, full = pg.AppendChanges(r.rectBuf[:0], &r.scratch, st.gen, st.ver)
				if nextGen == 0 {
					delete(r.sentPage, key)
					continue
				}
				if st.gen == nextGen && st.ver == nextVer && !full {
					continue
				}
			}
			firstForGen := st.gen != nextGen
			r.sentPage[key] = sentPageState{gen: nextGen, ver: nextVer}
			if full {
				r.rectBuf = append(r.rectBuf[:0], image.Rect(0, 0, pg.W, pg.H))
			} else if firstForGen && len(r.rectBuf) == 0 {
				r.rectBuf = append(r.rectBuf[:0], image.Rect(0, 0, 0, 0))
			}
			for j, rc := range r.rectBuf {
				var pix []byte
				stride := 0
				if !rc.Empty() && pg.BPP > 0 {
					stride = rc.Dx() * pg.BPP
					need := stride * rc.Dy()
					for len(r.pixBuf) <= bufIdx {
						r.pixBuf = append(r.pixBuf, nil)
					}
					if cap(r.pixBuf[bufIdx]) < need {
						r.pixBuf[bufIdx] = make([]byte, need)
					}
					pix = r.pixBuf[bufIdx][:need]
					bufIdx++
					srcStride := pg.W * pg.BPP
					for y := range rc.Dy() {
						srcOff := (rc.Min.Y+y)*srcStride + rc.Min.X*pg.BPP
						dstOff := y * stride
						copy(pix[dstOff:dstOff+stride], pg.Pix[srcOff:srcOff+stride])
					}
				}
				r.pkt.Resources.Pages = append(r.pkt.Resources.Pages, proto.AtlasPageDelta{
					Kind:      kind,
					BPP:       uint8(pg.BPP),
					FullReset: (firstForGen && j == 0) || full,
					PageID:    pid,
					W:         pg.W,
					H:         pg.H,
					Gen:       nextGen,
					Rect:      rc,
					Stride:    stride,
					Pix:       pix,
				})
			}
		}
	}
}
