package client

import (
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
)

type remoteRenderer struct {
	w      *remoteWindow
	mu     sync.Mutex
	writer gpu.StreamWriter

	width  int
	height int
	scale  float32

	seq       atomic.Uint64
	bufferAge atomic.Int32
	forceFull bool
	scratch   []byte
	ackCh     chan proto.FrameAck
	ackTimer  *time.Timer
}

func newRemoteRenderer(w *remoteWindow) *remoteRenderer {
	dw, dh, ds := w.Size()
	if ds <= 0 {
		ds = 1
	}
	t := time.NewTimer(time.Hour)
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	return &remoteRenderer{
		w:         w,
		width:     max(int(math.Round(dw*ds)), 1),
		height:    max(int(math.Round(dh*ds)), 1),
		scale:     float32(ds),
		forceFull: true,
		ackCh:     make(chan proto.FrameAck, 1),
		ackTimer:  t,
	}
}

func (r *remoteRenderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:        gpu.BackendVulkan, // indicates hardware-backed compositor destination
		PartialDamage:  true,
		SubpixelText:   true,
		BackdropBlur:   true,
		MaxTextureSize: 8192,
		MaxInFlight:    2,
	}
}

func (r *remoteRenderer) BufferAge() int {
	return int(r.bufferAge.Load())
}

func (r *remoteRenderer) Resize(width, height int, scale float32) error {
	r.mu.Lock()
	r.width = max(width, 1)
	r.height = max(height, 1)
	if scale > 0 {
		r.scale = scale
	}
	r.forceFull = true
	r.mu.Unlock()
	return nil
}

func (r *remoteRenderer) SetResidency(gpu.ResidencyTier) {}

func (r *remoteRenderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	var stats gpu.FrameStats
	if plan == nil || r.w == nil || r.w.b == nil {
		return stats, nil
	}
	b := r.w.b

	r.mu.Lock()
	forceFull := r.forceFull
	r.forceFull = false
	seq := r.seq.Add(1)

	// Drain any late ACK from a prior timeout before registering this sequence.
	select {
	case <-r.ackCh:
	default:
	}
	b.registerFrameWait(seq, r.ackCh)

	slot := int32(-1)
	var inline []byte
	var byteLen int
	encodeStart := time.Now()

	b.shmMu.RLock()
	shm := b.shm
	if shm != nil {
		idx := int(seq & 1)
		slotBuf := shm.SlotBytes(idx)
		if len(slotBuf) > 0 {
			pkt, err := r.writer.EncodeFrame(slotBuf[:0], plan, res, forceFull)
			if err != nil {
				b.shmMu.RUnlock()
				b.dropFrameWait(seq)
				r.mu.Unlock()
				return stats, err
			}
			byteLen = len(pkt)
			if byteLen <= len(slotBuf) && (byteLen == 0 || &pkt[0] == &slotBuf[0]) {
				slot = int32(idx)
			} else {
				r.scratch = pkt
				inline = pkt
			}
		}
	}
	b.shmMu.RUnlock()

	if shm == nil || (slot < 0 && inline == nil) {
		pkt, err := r.writer.EncodeFrame(r.scratch[:0], plan, res, forceFull)
		if err != nil {
			b.dropFrameWait(seq)
			r.mu.Unlock()
			return stats, err
		}
		r.scratch = pkt
		byteLen = len(pkt)
		inline = pkt
	}
	encodeNS := time.Since(encodeStart).Nanoseconds()

	fr := proto.FrameReady{
		WinID:    r.w.id,
		FrameSeq: seq,
		Slot:     slot,
		ByteLen:  uint32(byteLen),
		Width:    int32(plan.Viewport.Dx()),
		Height:   int32(plan.Viewport.Dy()),
		Scale:    plan.Scale,
		Full:     forceFull,
		Payload:  inline,
	}

	waitStart := time.Now()
	err := b.writeFrameReady(fr)
	if err != nil {
		b.dropFrameWait(seq)
		r.mu.Unlock()
		return stats, err
	}

	r.ackTimer.Reset(150 * time.Millisecond)
	select {
	case ack := <-r.ackCh:
		if !r.ackTimer.Stop() {
			select {
			case <-r.ackTimer.C:
			default:
			}
		}
		r.bufferAge.Store(ack.BufferAge)
		stats.PresentNS = ack.PresentNS
	case <-r.ackTimer.C:
		b.dropFrameWait(seq)
	case <-b.quitCh:
		if !r.ackTimer.Stop() {
			select {
			case <-r.ackTimer.C:
			default:
			}
		}
		b.dropFrameWait(seq)
	}
	waitNS := time.Since(waitStart).Nanoseconds()
	r.mu.Unlock()

	stats.EncodeNS = encodeNS
	stats.HostWaitNS = waitNS
	stats.UploadedBytes = uint64(byteLen)
	return stats, nil
}

func (r *remoteRenderer) Present() error { return nil }
func (r *remoteRenderer) Destroy()       {}
