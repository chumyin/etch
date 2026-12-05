package proto

import (
	"encoding/binary"
	"math"
	"time"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

// FrameReady is binary-encoded on hot paths.
type FrameReady struct {
	WinID    uint32
	FrameSeq uint64
	Slot     int32 // >=0 indicates SHM slot index; -1 means inline Payload follows
	ByteLen  uint32
	Width    int32
	Height   int32
	Scale    float32
	Full     bool
	Payload  []byte
}

func AppendFrameReady(dst []byte, f FrameReady) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, f.WinID)
	dst = binary.LittleEndian.AppendUint64(dst, f.FrameSeq)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(f.Slot))
	dst = binary.LittleEndian.AppendUint32(dst, f.ByteLen)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(f.Width))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(f.Height))
	dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(f.Scale))
	dst = append(dst, boolToByte(f.Full))
	if f.Slot < 0 && len(f.Payload) > 0 {
		dst = append(dst, f.Payload...)
	}
	return dst
}

func EncodeFrameReady(f FrameReady) []byte {
	n := 33
	if f.Slot < 0 {
		n += len(f.Payload)
	}
	return AppendFrameReady(make([]byte, 0, n), f)
}

func DecodeFrameReady(src []byte) (FrameReady, error) {
	if len(src) < 33 {
		return FrameReady{}, ErrBadPayload
	}
	f := FrameReady{
		WinID:    binary.LittleEndian.Uint32(src[0:4]),
		FrameSeq: binary.LittleEndian.Uint64(src[4:12]),
		Slot:     int32(binary.LittleEndian.Uint32(src[12:16])),
		ByteLen:  binary.LittleEndian.Uint32(src[16:20]),
		Width:    int32(binary.LittleEndian.Uint32(src[20:24])),
		Height:   int32(binary.LittleEndian.Uint32(src[24:28])),
		Scale:    math.Float32frombits(binary.LittleEndian.Uint32(src[28:32])),
		Full:     src[32] != 0,
	}
	if f.ByteLen > maxPayloadBytes {
		return FrameReady{}, ErrTooLarge
	}
	if f.Slot < 0 {
		if int(f.ByteLen) != len(src)-33 {
			return FrameReady{}, ErrBadPayload
		}
		f.Payload = src[33:]
	}
	return f, nil
}

type FrameAck struct {
	WinID     uint32
	FrameSeq  uint64
	BufferAge int32
	PresentNS int64
}

func AppendFrameAck(dst []byte, a FrameAck) []byte {
	var b [24]byte
	binary.LittleEndian.PutUint32(b[0:4], a.WinID)
	binary.LittleEndian.PutUint64(b[4:12], a.FrameSeq)
	binary.LittleEndian.PutUint32(b[12:16], uint32(a.BufferAge))
	binary.LittleEndian.PutUint64(b[16:24], uint64(a.PresentNS))
	return append(dst, b[:]...)
}

func EncodeFrameAck(a FrameAck) []byte {
	var b [24]byte
	binary.LittleEndian.PutUint32(b[0:4], a.WinID)
	binary.LittleEndian.PutUint64(b[4:12], a.FrameSeq)
	binary.LittleEndian.PutUint32(b[12:16], uint32(a.BufferAge))
	binary.LittleEndian.PutUint64(b[16:24], uint64(a.PresentNS))
	return b[:]
}

func DecodeFrameAck(src []byte) (FrameAck, error) {
	if len(src) < 24 {
		return FrameAck{}, ErrBadPayload
	}
	return FrameAck{
		WinID:     binary.LittleEndian.Uint32(src[0:4]),
		FrameSeq:  binary.LittleEndian.Uint64(src[4:12]),
		BufferAge: int32(binary.LittleEndian.Uint32(src[12:16])),
		PresentNS: int64(binary.LittleEndian.Uint64(src[16:24])),
	}, nil
}

type SurfaceEventMsg struct {
	WinID     uint32
	ReqID     uint64 // nonzero when Process A waits for SyncReply
	Event     driver.SurfaceEvent
	DragItems []DragItemWire // resolved data on DataDrop
}

func AppendSurfaceEvent(dst []byte, m SurfaceEventMsg) []byte {
	e := m.Event
	b := binary.LittleEndian.AppendUint32(dst, m.WinID)
	b = binary.LittleEndian.AppendUint64(b, m.ReqID)
	b = append(b,
		byte(e.Kind),
		byte(e.ScrollPhase),
		byte(e.Pointer),
		byte(e.Mods),
		boolToByte(e.Precise),
		boolToByte(e.Momentum),
		boolToByte(e.Swipe),
		boolToByte(e.Repeat),
		boolToByte(e.Replace),
		boolToByte(e.Canceled),
		boolToByte(e.Paced),
		0,
	)
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.Button)))
	b = append(b, e.Buttons)
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.Clicks)))
	b = binary.LittleEndian.AppendUint32(b, uint32(e.Key))
	b = binary.LittleEndian.AppendUint32(b, uint32(e.PhysicalKey))
	b = binary.LittleEndian.AppendUint32(b, uint32(e.Code))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.Caret)))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.CompositionSelStart)))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.CompositionSelEnd)))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.From)))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.To)))
	b = binary.LittleEndian.AppendUint64(b, e.ID)
	b = append(b, byte(e.Action))
	b = binary.LittleEndian.AppendUint64(b, uint64(e.Timestamp))
	b = binary.LittleEndian.AppendUint64(b, uint64(e.TargetPresent))
	b = binary.LittleEndian.AppendUint64(b, uint64(e.RefreshPeriod))

	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.X))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Y))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.DX))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.DY))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Scale))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Rotation))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Pressure))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Width))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Height))

	b = appendStr(b, e.Text)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(e.CompositionClauses)))
	for _, cl := range e.CompositionClauses {
		b = binary.LittleEndian.AppendUint32(b, uint32(int32(cl.Start)))
		b = binary.LittleEndian.AppendUint32(b, uint32(int32(cl.End)))
		b = append(b, boolToByte(cl.Selected))
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(e.Files)))
	for _, fn := range e.Files {
		b = appendStr(b, fn)
	}
	if e.Drag != nil {
		b = append(b, 1)
		b = appendStr(b, e.Drag.Session)
		b = binary.LittleEndian.AppendUint32(b, uint32(e.Drag.Operation))
		b = append(b, boolToByte(e.Drag.HasFiles), boolToByte(e.Drag.Resolved))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(e.Drag.Formats)))
		for _, fmtID := range e.Drag.Formats {
			b = appendStr(b, string(fmtID))
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(m.DragItems)))
		for _, item := range m.DragItems {
			b = binary.LittleEndian.AppendUint32(b, uint32(len(item.Formats)))
			for fmtID, data := range item.Formats {
				b = appendStr(b, string(fmtID))
				b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
				b = append(b, data...)
			}
		}
	} else {
		b = append(b, 0)
	}
	return b
}

func EncodeSurfaceEvent(m SurfaceEventMsg) []byte {
	return AppendSurfaceEvent(make([]byte, 0, 192), m)
}

func DecodeSurfaceEvent(src []byte) (SurfaceEventMsg, error) {
	if len(src) < 157 {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	var m SurfaceEventMsg
	m.WinID = binary.LittleEndian.Uint32(src[0:4])
	m.ReqID = binary.LittleEndian.Uint64(src[4:12])
	e := &m.Event
	e.Kind = driver.SurfaceEventKind(src[12])
	e.ScrollPhase = driver.ScrollPhase(src[13])
	e.Pointer = driver.PointerKind(src[14])
	e.Mods = driver.Modifiers(src[15])
	e.Precise = src[16] != 0
	e.Momentum = src[17] != 0
	e.Swipe = src[18] != 0
	e.Repeat = src[19] != 0
	e.Replace = src[20] != 0
	e.Canceled = src[21] != 0
	e.Paced = src[22] != 0
	off := 24
	e.Button = int(int32(binary.LittleEndian.Uint32(src[off : off+4])))
	e.Buttons = src[off+4]
	off += 5
	e.Clicks = int(int32(binary.LittleEndian.Uint32(src[off : off+4])))
	e.Key = driver.Key(binary.LittleEndian.Uint32(src[off+4 : off+8]))
	e.PhysicalKey = driver.Key(binary.LittleEndian.Uint32(src[off+8 : off+12]))
	e.Code = input.KeyCode(binary.LittleEndian.Uint32(src[off+12 : off+16]))
	e.Caret = int(int32(binary.LittleEndian.Uint32(src[off+16 : off+20])))
	e.CompositionSelStart = int(int32(binary.LittleEndian.Uint32(src[off+20 : off+24])))
	e.CompositionSelEnd = int(int32(binary.LittleEndian.Uint32(src[off+24 : off+28])))
	e.From = int(int32(binary.LittleEndian.Uint32(src[off+28 : off+32])))
	e.To = int(int32(binary.LittleEndian.Uint32(src[off+32 : off+36])))
	e.ID = binary.LittleEndian.Uint64(src[off+36 : off+44])
	e.Action = input.AccessActionKind(src[off+44])
	e.Timestamp = time.Duration(binary.LittleEndian.Uint64(src[off+45 : off+53]))
	e.TargetPresent = time.Duration(binary.LittleEndian.Uint64(src[off+53 : off+61]))
	e.RefreshPeriod = time.Duration(binary.LittleEndian.Uint64(src[off+61 : off+69]))
	off += 69

	if off+72 > len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	e.X = math.Float64frombits(binary.LittleEndian.Uint64(src[off : off+8]))
	e.Y = math.Float64frombits(binary.LittleEndian.Uint64(src[off+8 : off+16]))
	e.DX = math.Float64frombits(binary.LittleEndian.Uint64(src[off+16 : off+24]))
	e.DY = math.Float64frombits(binary.LittleEndian.Uint64(src[off+24 : off+32]))
	e.Scale = math.Float64frombits(binary.LittleEndian.Uint64(src[off+32 : off+40]))
	e.Rotation = math.Float64frombits(binary.LittleEndian.Uint64(src[off+40 : off+48]))
	e.Pressure = math.Float64frombits(binary.LittleEndian.Uint64(src[off+48 : off+56]))
	e.Width = math.Float64frombits(binary.LittleEndian.Uint64(src[off+56 : off+64]))
	e.Height = math.Float64frombits(binary.LittleEndian.Uint64(src[off+64 : off+72]))
	off += 72

	var ok bool
	if e.Text, ok = readStr(src, &off); !ok || off+4 > len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	ccnt := int(binary.LittleEndian.Uint32(src[off : off+4]))
	off += 4
	if ccnt < 0 || off+ccnt*9 > len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	if ccnt > 0 {
		e.CompositionClauses = make([]driver.CompositionClause, ccnt)
		for i := range e.CompositionClauses {
			e.CompositionClauses[i] = driver.CompositionClause{
				Start:    int(int32(binary.LittleEndian.Uint32(src[off : off+4]))),
				End:      int(int32(binary.LittleEndian.Uint32(src[off+4 : off+8]))),
				Selected: src[off+8] != 0,
			}
			off += 9
		}
	}
	if off+4 > len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	fcnt := int(binary.LittleEndian.Uint32(src[off : off+4]))
	off += 4
	if fcnt < 0 {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	if fcnt > 0 {
		e.Files = make([]string, fcnt)
		for i := range e.Files {
			if e.Files[i], ok = readStr(src, &off); !ok {
				return SurfaceEventMsg{}, ErrBadPayload
			}
		}
	}
	if off >= len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	if src[off] != 0 {
		off++
		sess, ok := readStr(src, &off)
		if !ok || off+10 > len(src) {
			return SurfaceEventMsg{}, ErrBadPayload
		}
		op := transfer.Operation(binary.LittleEndian.Uint32(src[off : off+4]))
		hasFiles := src[off+4] != 0
		resolved := src[off+5] != 0
		fmtCnt := int(binary.LittleEndian.Uint32(src[off+6 : off+10]))
		off += 10
		if fmtCnt < 0 {
			return SurfaceEventMsg{}, ErrBadPayload
		}
		var fmts []transfer.Format
		if fmtCnt > 0 {
			fmts = make([]transfer.Format, fmtCnt)
			for i := range fmts {
				s, ok := readStr(src, &off)
				if !ok {
					return SurfaceEventMsg{}, ErrBadPayload
				}
				fmts[i] = transfer.Format(s)
			}
		}
		if off+4 > len(src) {
			return SurfaceEventMsg{}, ErrBadPayload
		}
		icnt := int(binary.LittleEndian.Uint32(src[off : off+4]))
		off += 4
		if icnt < 0 {
			return SurfaceEventMsg{}, ErrBadPayload
		}
		var items []transfer.Item
		if icnt > 0 {
			m.DragItems = make([]DragItemWire, icnt)
			items = make([]transfer.Item, icnt)
			for i := range m.DragItems {
				if off+4 > len(src) {
					return SurfaceEventMsg{}, ErrBadPayload
				}
				fc := int(binary.LittleEndian.Uint32(src[off : off+4]))
				off += 4
				if fc < 0 {
					return SurfaceEventMsg{}, ErrBadPayload
				}
				fmap := make(map[transfer.Format][]byte, fc)
				for range fc {
					fk, ok := readStr(src, &off)
					if !ok || off+4 > len(src) {
						return SurfaceEventMsg{}, ErrBadPayload
					}
					dlen := int(binary.LittleEndian.Uint32(src[off : off+4]))
					off += 4
					if dlen < 0 || off+dlen > len(src) {
						return SurfaceEventMsg{}, ErrBadPayload
					}
					cp := append([]byte(nil), src[off:off+dlen]...)
					off += dlen
					fmap[transfer.Format(fk)] = cp
				}
				m.DragItems[i].Formats = fmap
				var reps []transfer.Representation
				for fk, val := range fmap {
					reps = append(reps, transfer.Bytes(fk, val))
				}
				items[i] = transfer.NewItem(reps...)
			}
		}
		e.Drag = &driver.DataDragEvent{
			Session:   sess,
			Operation: op,
			Formats:   fmts,
			HasFiles:  hasFiles,
			Resolved:  resolved,
			Data:      transfer.New(items...),
		}
	}
	return m, nil
}

type SyncReply struct {
	ReqID   uint64
	Outcome driver.EventOutcome
	DragOp  transfer.Operation
	Bool    bool
}

func AppendSyncReply(dst []byte, r SyncReply) []byte {
	var b [14]byte
	binary.LittleEndian.PutUint64(b[0:8], r.ReqID)
	b[8] = byte(r.Outcome)
	binary.LittleEndian.PutUint32(b[9:13], uint32(r.DragOp))
	b[13] = boolToByte(r.Bool)
	return append(dst, b[:]...)
}

func EncodeSyncReply(r SyncReply) []byte {
	var b [14]byte
	binary.LittleEndian.PutUint64(b[0:8], r.ReqID)
	b[8] = byte(r.Outcome)
	binary.LittleEndian.PutUint32(b[9:13], uint32(r.DragOp))
	b[13] = boolToByte(r.Bool)
	return b[:]
}

func DecodeSyncReply(src []byte) (SyncReply, error) {
	if len(src) < 14 {
		return SyncReply{}, ErrBadPayload
	}
	return SyncReply{
		ReqID:   binary.LittleEndian.Uint64(src[0:8]),
		Outcome: driver.EventOutcome(src[8]),
		DragOp:  transfer.Operation(binary.LittleEndian.Uint32(src[9:13])),
		Bool:    src[13] != 0,
	}, nil
}

// StateEntry is a single key/value record stored in the host Session State Vault.
type StateEntry struct {
	Key   string
	Value []byte
}

// StatePut upserts or deletes a Session State Vault key from Process B -> Process A.
type StatePut struct {
	Key    string
	Value  []byte
	Delete bool
}

// StateGet queries one key or all keys (All == true) from the Session State Vault.
type StateGet struct {
	ReqID uint64
	All   bool
	Key   string
}

// StateReply returns matching entries from the host Session State Vault.
type StateReply struct {
	ReqID   uint64
	Found   bool
	Entries []StateEntry
}

func AppendStatePut(dst []byte, p StatePut) []byte {
	dst = append(dst, boolToByte(p.Delete))
	dst = appendStr(dst, p.Key)
	return appendBytes(dst, p.Value)
}

func EncodeStatePut(p StatePut) []byte {
	return AppendStatePut(make([]byte, 0, 9+len(p.Key)+len(p.Value)), p)
}

func DecodeStatePut(src []byte) (StatePut, error) {
	if len(src) < 9 {
		return StatePut{}, ErrBadPayload
	}
	del := src[0] != 0
	off := 1
	key, ok := readStr(src, &off)
	if !ok {
		return StatePut{}, ErrBadPayload
	}
	val, ok := readBytesCopy(src, &off)
	if !ok || off != len(src) {
		return StatePut{}, ErrBadPayload
	}
	return StatePut{Key: key, Value: val, Delete: del}, nil
}

func AppendStateGet(dst []byte, g StateGet) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, g.ReqID)
	dst = append(dst, boolToByte(g.All))
	return appendStr(dst, g.Key)
}

func EncodeStateGet(g StateGet) []byte {
	return AppendStateGet(make([]byte, 0, 13+len(g.Key)), g)
}

func DecodeStateGet(src []byte) (StateGet, error) {
	if len(src) < 13 {
		return StateGet{}, ErrBadPayload
	}
	reqID := binary.LittleEndian.Uint64(src[0:8])
	all := src[8] != 0
	off := 9
	key, ok := readStr(src, &off)
	if !ok || off != len(src) {
		return StateGet{}, ErrBadPayload
	}
	return StateGet{ReqID: reqID, All: all, Key: key}, nil
}

func AppendStateReply(dst []byte, r StateReply) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, r.ReqID)
	dst = append(dst, boolToByte(r.Found))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(r.Entries)))
	for i := range r.Entries {
		dst = appendStr(dst, r.Entries[i].Key)
		dst = appendBytes(dst, r.Entries[i].Value)
	}
	return dst
}

func EncodeStateReply(r StateReply) []byte {
	n := 13
	for i := range r.Entries {
		n += 8 + len(r.Entries[i].Key) + len(r.Entries[i].Value)
	}
	return AppendStateReply(make([]byte, 0, n), r)
}

func DecodeStateReply(src []byte) (StateReply, error) {
	if len(src) < 13 {
		return StateReply{}, ErrBadPayload
	}
	reqID := binary.LittleEndian.Uint64(src[0:8])
	found := src[8] != 0
	cnt := int(binary.LittleEndian.Uint32(src[9:13]))
	off := 13
	if cnt < 0 || off+cnt*8 > len(src) {
		return StateReply{}, ErrBadPayload
	}
	var entries []StateEntry
	if cnt > 0 {
		entries = make([]StateEntry, cnt)
		for i := range entries {
			k, ok := readStr(src, &off)
			if !ok {
				return StateReply{}, ErrBadPayload
			}
			v, ok := readBytesCopy(src, &off)
			if !ok {
				return StateReply{}, ErrBadPayload
			}
			entries[i] = StateEntry{Key: k, Value: v}
		}
	}
	if off != len(src) {
		return StateReply{}, ErrBadPayload
	}
	return StateReply{ReqID: reqID, Found: found, Entries: entries}, nil
}

func appendBytes(dst, b []byte) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(b)))
	return append(dst, b...)
}

func readBytesCopy(src []byte, off *int) ([]byte, bool) {
	if *off+4 > len(src) {
		return nil, false
	}
	n := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
	*off += 4
	if n < 0 || n > maxPayloadBytes || *off+n > len(src) {
		return nil, false
	}
	if n == 0 {
		return nil, true
	}
	cp := make([]byte, n)
	copy(cp, src[*off:*off+n])
	*off += n
	return cp, true
}

func appendStr(dst []byte, s string) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

func readStr(src []byte, off *int) (string, bool) {
	if *off+4 > len(src) {
		return "", false
	}
	n := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
	*off += 4
	if n < 0 || *off+n > len(src) {
		return "", false
	}
	if n == 0 {
		return "", true
	}
	s := string(src[*off : *off+n])
	*off += n
	return s, true
}

func boolToByte(v bool) byte {
	if v {
		return 1
	}
	return 0
}
