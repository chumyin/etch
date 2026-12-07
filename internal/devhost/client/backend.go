package client

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/stub"
)

var (
	errClosed    = errors.New("devhost/client: connection closed")
	activeClient atomic.Pointer[Backend]
)

// ActiveBackend returns the currently initialized live-host client backend, if any.
func ActiveBackend() *Backend {
	return activeClient.Load()
}

type rpcResult struct {
	kind    proto.MsgKind
	payload []byte
	err     error
}

type frameAckWaiter struct {
	ch chan proto.FrameAck
}

// Backend implements driver.Backend over Process A's Scene Host socket + SHM ring.
type Backend struct {
	stub.Backend

	addr   string
	h      driver.AppHandler
	mainID atomic.Uint64

	conn         net.Conn
	sendMu       sync.Mutex
	writer       *proto.FrameWriter
	writeScratch []byte
	shmMu        sync.RWMutex
	shm          *proto.SHMRing

	ack            proto.HelloAck
	clockOffset    time.Duration
	hasClockOffset bool
	winMu          sync.RWMutex
	wins           map[uint32]*remoteWindow
	single         *remoteWindow // current primary window when single-window mode

	initMu       sync.Mutex
	pendingWait  map[proto.MsgKind]chan rpcResult
	ackWaitMu    sync.Mutex
	fastAckSeq   uint64
	fastAckCh    chan proto.FrameAck
	frameWait    map[uint64]chan proto.FrameAck
	stateMu      sync.Mutex
	nextStateReq uint64
	stateWait    map[uint64]chan proto.StateReply

	signalCh chan struct{}
	wakeCh   chan struct{}
	evCh     chan incomingMsg
	hasPeek  bool
	peek     incomingMsg
	quitCh   chan struct{}
	quitOnce sync.Once
	closed   atomic.Bool
}

type incomingMsg struct {
	kind    proto.MsgKind
	payload []byte
	surface proto.SurfaceEventMsg
}

// NewBackend constructs a remote client backend dialing addr on Init.
func NewBackend(addr string) *Backend {
	return &Backend{
		addr:        addr,
		wins:        make(map[uint32]*remoteWindow),
		pendingWait: make(map[proto.MsgKind]chan rpcResult),
		frameWait:   make(map[uint64]chan proto.FrameAck),
		stateWait:   make(map[uint64]chan proto.StateReply),
		signalCh:    make(chan struct{}, 1),
		wakeCh:      make(chan struct{}, 1),
		evCh:        make(chan incomingMsg, 256),
		quitCh:      make(chan struct{}),
	}
}

func (b *Backend) Name() string { return "devhost/remote" }

func (b *Backend) Init(h driver.AppHandler, opts driver.AppOptions) error {
	b.h = h
	b.mainID.Store(goroutineID())

	conn, err := proto.Dial(b.addr)
	if err != nil {
		return err
	}
	b.conn = conn
	b.sendMu.Lock()
	b.writer = proto.NewFrameWriter(conn)
	b.sendMu.Unlock()

	helloCh := b.armWaiter(proto.MsgHelloAck)
	go b.readLoop()

	t0 := driver.MonotonicNow()
	if err := b.writeJSON(proto.MsgHello, proto.Hello{
		Version: proto.ProtocolVersion,
		PID:     os.Getpid(),
		AppName: opts.Name,
	}); err != nil {
		b.closeConn()
		return err
	}

	var res rpcResult
	select {
	case res = <-helloCh:
	case <-time.After(5 * time.Second):
		b.closeConn()
		return errors.New("devhost/client: hello handshake timed out")
	}
	t1 := driver.MonotonicNow()
	if res.err != nil {
		b.closeConn()
		return res.err
	}
	ack, err := proto.DecodeJSON[proto.HelloAck](res.payload)
	if err != nil {
		b.closeConn()
		return err
	}
	b.ack = ack
	if ack.HostMonoNS > 0 {
		tMid := t0 + (t1-t0)/2
		b.clockOffset = tMid - time.Duration(ack.HostMonoNS)
		b.hasClockOffset = true
	}
	if ack.SHMPath != "" && ack.SHMSlotSize > 0 {
		if shm, err := proto.OpenSHM(ack.SHMPath, ack.SHMSlotSize); err == nil {
			b.shmMu.Lock()
			b.shm = shm
			b.shmMu.Unlock()
		}
	}
	activeClient.Store(b)
	return nil
}

func (b *Backend) Run() error {
	b.mainID.Store(goroutineID())
	if b.h != nil {
		b.h.Ready()
	}
	for {
		select {
		case <-b.quitCh:
			b.closeConn()
			return nil
		default:
		}
		if b.hasPeek {
			msg := b.peek
			b.peek = incomingMsg{}
			b.hasPeek = false
			b.handleIncomingOrCoalesce(msg)
			continue
		}
		select {
		case <-b.quitCh:
			b.closeConn()
			return nil
		case <-b.signalCh:
			if b.h != nil {
				b.h.Dispatch()
			}
		case msg := <-b.evCh:
			b.handleIncomingOrCoalesce(msg)
		case <-b.wakeCh:
		}
	}
}

func (b *Backend) Quit() {
	b.quitOnce.Do(func() {
		close(b.quitCh)
	})
	_ = b.writeMsg(proto.MsgQuit, nil)
	b.closeConn()
}

func (b *Backend) IsMainThread() bool {
	mid := b.mainID.Load()
	return mid == 0 || goroutineID() == mid
}

func (b *Backend) Signal() {
	select {
	case b.signalCh <- struct{}{}:
	default:
	}
}

func (b *Backend) Step() {
	if b.hasPeek {
		msg := b.peek
		b.peek = incomingMsg{}
		b.hasPeek = false
		b.handleIncomingOrCoalesce(msg)
		return
	}
	t := time.NewTimer(25 * time.Millisecond)
	defer t.Stop()
	select {
	case <-b.signalCh:
		if b.h != nil {
			b.h.Dispatch()
		}
	case msg := <-b.evCh:
		b.handleIncomingOrCoalesce(msg)
	case <-b.wakeCh:
	case <-b.quitCh:
	case <-t.C:
	}
}

func (b *Backend) Wake() {
	select {
	case b.wakeCh <- struct{}{}:
	default:
	}
}

func (b *Backend) Screen() driver.Screen { return remoteScreen{ack: b.ack} }
func (b *Backend) Theme() driver.Theme   { return remoteTheme{ack: b.ack} }

func (b *Backend) armWaiter(kind proto.MsgKind) chan rpcResult {
	ch := make(chan rpcResult, 1)
	b.initMu.Lock()
	b.pendingWait[kind] = ch
	b.initMu.Unlock()
	return ch
}

func (b *Backend) closeConn() {
	if b.closed.Swap(true) {
		return
	}
	activeClient.CompareAndSwap(b, nil)
	if b.conn != nil {
		_ = b.conn.Close()
	}
	b.shmMu.Lock()
	shm := b.shm
	b.shm = nil
	b.shmMu.Unlock()
	if shm != nil {
		shm.Close()
	}
}

func (b *Backend) writeMsg(kind proto.MsgKind, payload []byte) error {
	if b.closed.Load() {
		return errClosed
	}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	if b.writer != nil {
		return b.writer.WriteFrame(kind, payload)
	}
	if b.conn == nil {
		return errClosed
	}
	return proto.WriteMsg(b.conn, kind, payload)
}

func (b *Backend) writeFrameReady(fr proto.FrameReady) error {
	if b.closed.Load() {
		return errClosed
	}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	if b.writer == nil {
		return errClosed
	}
	b.writeScratch = proto.AppendFrameReady(b.writeScratch[:0], fr)
	return b.writer.WriteFrame(proto.MsgFrameReady, b.writeScratch)
}

func (b *Backend) writeSyncReply(sr proto.SyncReply) error {
	if b.closed.Load() {
		return errClosed
	}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	if b.writer == nil {
		return errClosed
	}
	b.writeScratch = proto.AppendSyncReply(b.writeScratch[:0], sr)
	return b.writer.WriteFrame(proto.MsgSyncReply, b.writeScratch)
}

// StatePut stores val under key in Process A's persistent Session State Vault.
func (b *Backend) StatePut(key string, val []byte) error {
	if key == "" {
		return errors.New("devhost/client: empty state vault key")
	}
	if b == nil || b.closed.Load() {
		return errClosed
	}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	if b.writer == nil {
		return errClosed
	}
	b.writeScratch = proto.AppendStatePut(b.writeScratch[:0], proto.StatePut{Key: key, Value: val})
	return b.writer.WriteFrame(proto.MsgStatePut, b.writeScratch)
}

// StateDelete removes key from Process A's persistent Session State Vault.
func (b *Backend) StateDelete(key string) error {
	if key == "" {
		return nil
	}
	if b == nil || b.closed.Load() {
		return errClosed
	}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	if b.writer == nil {
		return errClosed
	}
	b.writeScratch = proto.AppendStatePut(b.writeScratch[:0], proto.StatePut{Key: key, Delete: true})
	return b.writer.WriteFrame(proto.MsgStatePut, b.writeScratch)
}

// StateClear empties Process A's persistent Session State Vault.
func (b *Backend) StateClear() error {
	if b == nil {
		return errClosed
	}
	return b.writeMsg(proto.MsgStateClear, nil)
}

// StateGet fetches key from Process A's persistent Session State Vault.
func (b *Backend) StateGet(key string) ([]byte, bool, error) {
	if key == "" {
		return nil, false, nil
	}
	rep, err := b.queryStateVault(false, key)
	if err != nil {
		return nil, false, err
	}
	if !rep.Found || len(rep.Entries) == 0 {
		return nil, false, nil
	}
	return rep.Entries[0].Value, true, nil
}

// StateGetAll fetches all entries stored in Process A's persistent Session State Vault.
func (b *Backend) StateGetAll() (map[string][]byte, error) {
	rep, err := b.queryStateVault(true, "")
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(rep.Entries))
	for _, e := range rep.Entries {
		out[e.Key] = e.Value
	}
	return out, nil
}

func (b *Backend) queryStateVault(all bool, key string) (proto.StateReply, error) {
	if b == nil || b.closed.Load() {
		return proto.StateReply{}, errClosed
	}
	ch := make(chan proto.StateReply, 1)
	b.stateMu.Lock()
	b.nextStateReq++
	reqID := b.nextStateReq
	b.stateWait[reqID] = ch
	b.stateMu.Unlock()

	b.sendMu.Lock()
	var werr error
	if b.writer == nil {
		werr = errClosed
	} else {
		b.writeScratch = proto.AppendStateGet(b.writeScratch[:0], proto.StateGet{
			ReqID: reqID,
			All:   all,
			Key:   key,
		})
		werr = b.writer.WriteFrame(proto.MsgStateGet, b.writeScratch)
	}
	b.sendMu.Unlock()
	if werr != nil {
		b.stateMu.Lock()
		delete(b.stateWait, reqID)
		b.stateMu.Unlock()
		return proto.StateReply{}, werr
	}

	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	select {
	case rep, ok := <-ch:
		if !ok {
			return proto.StateReply{}, errClosed
		}
		return rep, nil
	case <-b.quitCh:
		b.stateMu.Lock()
		delete(b.stateWait, reqID)
		b.stateMu.Unlock()
		return proto.StateReply{}, errClosed
	case <-t.C:
		b.stateMu.Lock()
		delete(b.stateWait, reqID)
		b.stateMu.Unlock()
		return proto.StateReply{}, errors.New("devhost/client: state vault query timed out")
	}
}

func (b *Backend) writeJSON(kind proto.MsgKind, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.writeMsg(kind, raw)
}

func (b *Backend) registerFrameWait(seq uint64, ch chan proto.FrameAck) {
	b.ackWaitMu.Lock()
	if b.fastAckCh == nil {
		b.fastAckSeq = seq
		b.fastAckCh = ch
	} else {
		b.frameWait[seq] = ch
	}
	b.ackWaitMu.Unlock()
}

func (b *Backend) dropFrameWait(seq uint64) {
	b.ackWaitMu.Lock()
	if seq == b.fastAckSeq {
		b.fastAckSeq = 0
		b.fastAckCh = nil
	} else {
		delete(b.frameWait, seq)
	}
	b.ackWaitMu.Unlock()
}

func (b *Backend) readLoop() {
	defer func() {
		b.initMu.Lock()
		for k, ch := range b.pendingWait {
			delete(b.pendingWait, k)
			ch <- rpcResult{err: io.EOF}
		}
		b.initMu.Unlock()

		b.ackWaitMu.Lock()
		b.fastAckSeq = 0
		b.fastAckCh = nil
		clear(b.frameWait)
		b.ackWaitMu.Unlock()

		b.stateMu.Lock()
		for id, ch := range b.stateWait {
			delete(b.stateWait, id)
			close(ch)
		}
		b.stateMu.Unlock()

		b.quitOnce.Do(func() {
			close(b.quitCh)
		})
	}()

	fr := proto.NewFrameReader(b.conn)
	for {
		kind, payload, err := fr.ReadFrame()
		if err != nil {
			return
		}
		switch kind {
		case proto.MsgHelloAck, proto.MsgWindowCreated:
			b.initMu.Lock()
			ch := b.pendingWait[kind]
			delete(b.pendingWait, kind)
			b.initMu.Unlock()
			if ch != nil {
				cp := append([]byte(nil), payload...)
				ch <- rpcResult{kind: kind, payload: cp}
			}
		case proto.MsgFrameAck:
			if ack, err := proto.DecodeFrameAck(payload); err == nil {
				b.ackWaitMu.Lock()
				var ch chan proto.FrameAck
				if ack.FrameSeq == b.fastAckSeq && b.fastAckCh != nil {
					ch = b.fastAckCh
					b.fastAckSeq = 0
					b.fastAckCh = nil
				} else {
					ch = b.frameWait[ack.FrameSeq]
					delete(b.frameWait, ack.FrameSeq)
				}
				b.ackWaitMu.Unlock()
				if ch != nil {
					select {
					case ch <- ack:
					default:
					}
				}
			}
		case proto.MsgSurfaceEvent:
			if ev, err := proto.DecodeSurfaceEvent(payload); err == nil {
				select {
				case b.evCh <- incomingMsg{kind: proto.MsgSurfaceEvent, surface: ev}:
				case <-b.quitCh:
					return
				}
			}
		case proto.MsgStateReply:
			if rep, err := proto.DecodeStateReply(payload); err == nil {
				b.stateMu.Lock()
				ch := b.stateWait[rep.ReqID]
				delete(b.stateWait, rep.ReqID)
				b.stateMu.Unlock()
				if ch != nil {
					ch <- rep
				}
			}
		case proto.MsgQuit:
			b.quitOnce.Do(func() {
				close(b.quitCh)
			})
			return
		default:
			cp := append([]byte(nil), payload...)
			select {
			case b.evCh <- incomingMsg{kind: kind, payload: cp}:
			case <-b.quitCh:
				return
			}
		}
	}
}

func (b *Backend) lookupWindow(winID uint32) *remoteWindow {
	b.winMu.RLock()
	w := b.wins[winID]
	if w == nil {
		w = b.single
	}
	b.winMu.RUnlock()
	return w
}

func (b *Backend) nextIncomingNonBlock() (incomingMsg, bool) {
	if b.hasPeek {
		msg := b.peek
		b.peek = incomingMsg{}
		b.hasPeek = false
		return msg, true
	}
	select {
	case msg := <-b.evCh:
		return msg, true
	default:
		return incomingMsg{}, false
	}
}

func canCoalesceScroll(cur proto.SurfaceEventMsg, nxt incomingMsg) bool {
	if nxt.kind != proto.MsgSurfaceEvent || nxt.surface.ReqID != 0 || nxt.surface.WinID != cur.WinID {
		return false
	}
	a := cur.Event
	b := nxt.surface.Event
	return b.Kind == driver.PointerScroll &&
		b.ScrollPhase == a.ScrollPhase &&
		b.Precise == a.Precise &&
		b.Momentum == a.Momentum &&
		b.Swipe == a.Swipe &&
		b.Mods == a.Mods
}

func (b *Backend) handleIncomingOrCoalesce(msg incomingMsg) {
	if msg.kind == proto.MsgSurfaceEvent && msg.surface.ReqID == 0 && msg.surface.Event.Kind == driver.PointerScroll {
		for {
			nxt, ok := b.nextIncomingNonBlock()
			if !ok {
				break
			}
			if !canCoalesceScroll(msg.surface, nxt) {
				b.peek = nxt
				b.hasPeek = true
				break
			}
			msg.surface.Event.DX += nxt.surface.Event.DX
			msg.surface.Event.DY += nxt.surface.Event.DY
			msg.surface.Event.X = nxt.surface.Event.X
			msg.surface.Event.Y = nxt.surface.Event.Y
			msg.surface.Event.Timestamp = nxt.surface.Event.Timestamp
			msg.surface.Event.TargetPresent = nxt.surface.Event.TargetPresent
			msg.surface.Event.RefreshPeriod = nxt.surface.Event.RefreshPeriod
		}
	}
	b.handleIncoming(msg)
}

func (b *Backend) handleIncoming(msg incomingMsg) {
	switch msg.kind {
	case proto.MsgWindowEvent:
		ev, err := proto.DecodeJSON[proto.WindowEvent](msg.payload)
		if err != nil {
			return
		}
		w := b.lookupWindow(ev.WinID)
		if w == nil {
			return
		}
		w.handleWindowEvent(ev)
	case proto.MsgSurfaceEvent:
		ev := msg.surface
		w := b.lookupWindow(ev.WinID)
		if w == nil {
			return
		}
		w.handleSurfaceEvent(ev)
	case proto.MsgDragDone:
		dd, err := proto.DecodeJSON[proto.DragDone](msg.payload)
		if err != nil {
			return
		}
		w := b.lookupWindow(dd.WinID)
		if w == nil {
			return
		}
		w.handleDragDone(dd)
	case proto.MsgMenuClick:
		mc, err := proto.DecodeJSON[proto.MenuClickMsg](msg.payload)
		if err != nil {
			return
		}
		b.handleMenuClick(mc)
	}
}

type remoteScreen struct{ ack proto.HelloAck }

func (s remoteScreen) Displays() []driver.Display {
	if len(s.ack.Displays) > 0 {
		return append([]driver.Display(nil), s.ack.Displays...)
	}
	sc := s.ack.Scale
	if sc <= 0 {
		sc = 2
	}
	return []driver.Display{{
		ID:          1,
		Label:       "Live Display",
		Bounds:      driver.Rect{Width: 1920, Height: 1080},
		WorkArea:    driver.Rect{Width: 1920, Height: 1040},
		ScaleFactor: sc,
		Primary:     true,
	}}
}

func (remoteScreen) CursorPoint() driver.Point { return driver.Point{} }

type remoteTheme struct{ ack proto.HelloAck }

func (t remoteTheme) IsDark() bool                      { return t.ack.Dark }
func (remoteTheme) SetSource(string)                    {}
func (remoteTheme) UIFont() string                      { return "" }
func (remoteTheme) FontRendering() driver.FontRendering { return driver.FontRendering{} }
func (t remoteTheme) Preferences() driver.Preferences   { return t.ack.Prefs }

func goroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	var id uint64
	for i := len("goroutine "); i < n; i++ {
		c := buf[i]
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + uint64(c-'0')
	}
	return id
}
