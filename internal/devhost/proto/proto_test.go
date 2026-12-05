package proto

import (
	"bytes"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

func TestProtoMessageCodecs(t *testing.T) {
	t.Parallel()
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	inEv := SurfaceEventMsg{
		WinID: 7,
		ReqID: 99,
		Event: driver.SurfaceEvent{
			Kind:          driver.KeyPressed,
			X:             123.5,
			Y:             45.25,
			Key:           driver.KeyA,
			PhysicalKey:   driver.KeyA,
			Mods:          driver.ModSuper | driver.ModShift,
			Text:          "A",
			Files:         []string{"/tmp/a.txt"},
			Timestamp:     42 * time.Millisecond,
			TargetPresent: 58 * time.Millisecond,
			RefreshPeriod: 8333333 * time.Nanosecond,
			Drag: &driver.DataDragEvent{
				Session:   "drag-1",
				Operation: transfer.Copy,
				Formats:   []transfer.Format{transfer.Text},
				HasFiles:  true,
				Resolved:  true,
			},
		},
		DragItems: []DragItemWire{
			{Formats: map[transfer.Format][]byte{transfer.Text: []byte("hello")}},
		},
	}

	errCh := make(chan error, 1)
	go func() {
		if err := WriteMsg(c1, MsgSurfaceEvent, EncodeSurfaceEvent(inEv)); err != nil {
			errCh <- err
			return
		}
		if err := WriteMsg(c1, MsgFrameReady, EncodeFrameReady(FrameReady{
			WinID:    7,
			FrameSeq: 12,
			Slot:     -1,
			ByteLen:  3,
			Width:    800,
			Height:   600,
			Scale:    2,
			Full:     true,
			Payload:  []byte{1, 2, 3},
		})); err != nil {
			errCh <- err
			return
		}
		errCh <- WriteMsg(c1, MsgSyncReply, EncodeSyncReply(SyncReply{
			ReqID:   99,
			Outcome: driver.OutcomeHandled,
			DragOp:  transfer.Copy,
			Bool:    true,
		}))
	}()

	kind, raw, err := ReadMsg(c2)
	if err != nil || kind != MsgSurfaceEvent {
		t.Fatalf("ReadMsg SurfaceEvent: kind=%v err=%v", kind, err)
	}
	outEv, err := DecodeSurfaceEvent(raw)
	if err != nil {
		t.Fatalf("DecodeSurfaceEvent: %v", err)
	}
	gotDragText := ""
	if outEv.Event.Drag != nil && len(outEv.Event.Drag.Data.Items()) > 0 {
		if b, rerr := outEv.Event.Drag.Data.Items()[0].Read(transfer.Text); rerr == nil {
			gotDragText = string(b)
		}
	}
	if outEv.WinID != 7 || outEv.ReqID != 99 || outEv.Event.Key != driver.KeyA || outEv.Event.Text != "A" ||
		outEv.Event.Timestamp != 42*time.Millisecond || outEv.Event.TargetPresent != 58*time.Millisecond ||
		outEv.Event.RefreshPeriod != 8333333*time.Nanosecond ||
		outEv.Event.Drag == nil || outEv.Event.Drag.Session != "drag-1" || gotDragText != "hello" {
		t.Fatalf("decoded SurfaceEvent mismatch: %+v text=%q", outEv, gotDragText)
	}

	kind, raw, err = ReadMsg(c2)
	if err != nil || kind != MsgFrameReady {
		t.Fatalf("ReadMsg FrameReady: kind=%v err=%v", kind, err)
	}
	fr, err := DecodeFrameReady(raw)
	if err != nil || fr.FrameSeq != 12 || !fr.Full || !bytes.Equal(fr.Payload, []byte{1, 2, 3}) {
		t.Fatalf("DecodeFrameReady mismatch: %+v err=%v", fr, err)
	}

	kind, raw, err = ReadMsg(c2)
	if err != nil || kind != MsgSyncReply {
		t.Fatalf("ReadMsg SyncReply: kind=%v err=%v", kind, err)
	}
	sr, err := DecodeSyncReply(raw)
	if err != nil || sr.ReqID != 99 || sr.Outcome != driver.OutcomeHandled || sr.DragOp != transfer.Copy || !sr.Bool {
		t.Fatalf("DecodeSyncReply mismatch: %+v err=%v", sr, err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("writer error: %v", err)
	}
}

func TestSHMRingRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "ring.shm")
	srv, err := CreateSHM(path, 4096)
	if err != nil {
		t.Skipf("SHM unavailable on this platform: %v", err)
	}
	defer srv.Close()

	cli, err := OpenSHM(path, 4096)
	if err != nil {
		t.Fatalf("OpenSHM: %v", err)
	}
	defer cli.Close()

	payload := []byte("etch-live-shm-frame")
	copy(cli.SlotBytes(1), payload)
	got := srv.SlotBytes(1)[:len(payload)]
	if !bytes.Equal(got, payload) {
		t.Fatalf("SHM mismatch: got=%q want=%q", got, payload)
	}
}

func TestFrameReaderZeroCopyAndErrors(t *testing.T) {
	t.Parallel()
	var wire bytes.Buffer

	ack := FrameAck{WinID: 3, FrameSeq: 41, BufferAge: 1, PresentNS: 123456}
	frReady := FrameReady{WinID: 3, FrameSeq: 41, Slot: 0, ByteLen: 4096, Width: 1280, Height: 720, Scale: 2, Full: false}
	ev := SurfaceEventMsg{
		WinID: 3,
		ReqID: 7,
		Event: driver.SurfaceEvent{Kind: driver.PointerMove, X: 42.5, Y: 99.25},
	}
	sr := SyncReply{ReqID: 7, Outcome: driver.OutcomeHandled, Bool: true}
	big := make([]byte, frameReaderMaxRetainBytes+17)
	big[0] = 0xAA
	big[len(big)-1] = 0x55

	if err := WriteMsg(&wire, MsgFrameReady, EncodeFrameReady(frReady)); err != nil {
		t.Fatal(err)
	}
	if err := WriteMsg(&wire, MsgFrameAck, EncodeFrameAck(ack)); err != nil {
		t.Fatal(err)
	}
	if err := WriteMsg(&wire, MsgSurfaceEvent, EncodeSurfaceEvent(ev)); err != nil {
		t.Fatal(err)
	}
	if err := WriteMsg(&wire, MsgSyncReply, EncodeSyncReply(sr)); err != nil {
		t.Fatal(err)
	}
	if err := WriteMsg(&wire, MsgQuit, nil); err != nil {
		t.Fatal(err)
	}
	if err := WriteMsg(&wire, MsgFrameReady, AppendFrameReady(nil, FrameReady{
		WinID:   3,
		Slot:    -1,
		ByteLen: uint32(len(big)),
		Payload: big,
	})); err != nil {
		t.Fatal(err)
	}
	fw := NewFrameWriter(&wire)
	if err := fw.WriteFrame(MsgFrameAck, AppendFrameAck(nil, ack)); err != nil {
		t.Fatal(err)
	}
	if err := fw.WriteFrame(MsgFrameReady, AppendFrameReady(nil, FrameReady{
		WinID:   3,
		Slot:    -1,
		ByteLen: uint32(len(big)),
		Payload: big,
	})); err != nil {
		t.Fatal(err)
	}

	fr := NewFrameReader(&wire)

	k, p, err := fr.ReadFrame()
	if err != nil || k != MsgFrameReady {
		t.Fatalf("FrameReady read failed: k=%v err=%v", k, err)
	}
	gotFR, err := DecodeFrameReady(p)
	if err != nil || gotFR.WinID != frReady.WinID || gotFR.FrameSeq != frReady.FrameSeq ||
		gotFR.Slot != frReady.Slot || gotFR.ByteLen != frReady.ByteLen ||
		gotFR.Width != frReady.Width || gotFR.Height != frReady.Height ||
		gotFR.Scale != frReady.Scale || gotFR.Full != frReady.Full {
		t.Fatalf("DecodeFrameReady mismatch: %+v err=%v", gotFR, err)
	}

	k, p, err = fr.ReadFrame()
	if err != nil || k != MsgFrameAck {
		t.Fatalf("FrameAck read failed: k=%v err=%v", k, err)
	}
	gotAck, err := DecodeFrameAck(p)
	if err != nil || gotAck != ack {
		t.Fatalf("DecodeFrameAck mismatch: %+v err=%v", gotAck, err)
	}

	k, p, err = fr.ReadFrame()
	if err != nil || k != MsgSurfaceEvent {
		t.Fatalf("SurfaceEvent read failed: k=%v err=%v", k, err)
	}
	gotEv, err := DecodeSurfaceEvent(p)
	if err != nil || gotEv.WinID != 3 || gotEv.ReqID != 7 || gotEv.Event.X != 42.5 {
		t.Fatalf("DecodeSurfaceEvent mismatch: %+v err=%v", gotEv, err)
	}

	k, p, err = fr.ReadFrame()
	if err != nil || k != MsgSyncReply {
		t.Fatalf("SyncReply read failed: k=%v err=%v", k, err)
	}
	gotSR, err := DecodeSyncReply(p)
	if err != nil || gotSR != sr {
		t.Fatalf("DecodeSyncReply mismatch: %+v err=%v", gotSR, err)
	}

	k, p, err = fr.ReadFrame()
	if err != nil || k != MsgQuit || len(p) != 0 {
		t.Fatalf("MsgQuit read failed: k=%v len=%d err=%v", k, len(p), err)
	}

	k, p, err = fr.ReadFrame()
	if err != nil || k != MsgFrameReady {
		t.Fatalf("Large FrameReady read failed: k=%v err=%v", k, err)
	}
	gotBig, err := DecodeFrameReady(p)
	if err != nil || !bytes.Equal(gotBig.Payload, big) {
		t.Fatalf("Large FrameReady payload mismatch: len=%d err=%v", len(gotBig.Payload), err)
	}

	k, p, err = fr.ReadFrame()
	if err != nil || k != MsgFrameAck {
		t.Fatalf("FrameWriter small read failed: k=%v err=%v", k, err)
	}
	if gotSmall, err := DecodeFrameAck(p); err != nil || gotSmall != ack {
		t.Fatalf("FrameWriter small ack mismatch: %+v err=%v", gotSmall, err)
	}

	k, p, err = fr.ReadFrame()
	if err != nil || k != MsgFrameReady {
		t.Fatalf("FrameWriter large read failed: k=%v err=%v", k, err)
	}
	if gotLarge, err := DecodeFrameReady(p); err != nil || !bytes.Equal(gotLarge.Payload, big) {
		t.Fatalf("FrameWriter large payload mismatch: len=%d err=%v", len(gotLarge.Payload), err)
	}

	// Bad magic check.
	bad := bytes.NewReader([]byte{0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0})
	if _, _, err := NewFrameReader(bad).ReadFrame(); err != ErrBadFrame {
		t.Fatalf("expected ErrBadFrame, got %v", err)
	}
}

func TestAppendEncodersParity(t *testing.T) {
	t.Parallel()
	fr := FrameReady{WinID: 9, FrameSeq: 123, Slot: 1, ByteLen: 1024, Width: 800, Height: 600, Scale: 1.5, Full: true}
	if !bytes.Equal(AppendFrameReady(nil, fr), EncodeFrameReady(fr)) {
		t.Fatal("AppendFrameReady != EncodeFrameReady")
	}
	ack := FrameAck{WinID: 9, FrameSeq: 123, BufferAge: 2, PresentNS: 987654}
	if !bytes.Equal(AppendFrameAck(nil, ack), EncodeFrameAck(ack)) {
		t.Fatal("AppendFrameAck != EncodeFrameAck")
	}
	sr := SyncReply{ReqID: 55, Outcome: driver.OutcomeHandled, DragOp: transfer.Copy, Bool: true}
	if !bytes.Equal(AppendSyncReply(nil, sr), EncodeSyncReply(sr)) {
		t.Fatal("AppendSyncReply != EncodeSyncReply")
	}
	ev := SurfaceEventMsg{WinID: 9, ReqID: 55, Event: driver.SurfaceEvent{Kind: driver.KeyPressed, Key: driver.KeySpace, Text: " "}}
	if !bytes.Equal(AppendSurfaceEvent(nil, ev), EncodeSurfaceEvent(ev)) {
		t.Fatal("AppendSurfaceEvent != EncodeSurfaceEvent")
	}
}

func TestProtoStateVaultCodecs(t *testing.T) {
	t.Parallel()
	put := StatePut{Key: "nav.route", Value: []byte(`{"tab":"billing"}`), Delete: false}
	rawPut := EncodeStatePut(put)
	if !bytes.Equal(AppendStatePut(nil, put), rawPut) {
		t.Fatal("AppendStatePut != EncodeStatePut")
	}
	gotPut, err := DecodeStatePut(rawPut)
	if err != nil || gotPut.Key != put.Key || gotPut.Delete || !bytes.Equal(gotPut.Value, put.Value) {
		t.Fatalf("DecodeStatePut mismatch: %+v err=%v", gotPut, err)
	}

	delPut := StatePut{Key: "nav.route", Delete: true}
	gotDel, err := DecodeStatePut(EncodeStatePut(delPut))
	if err != nil || gotDel.Key != "nav.route" || !gotDel.Delete || len(gotDel.Value) != 0 {
		t.Fatalf("DecodeStatePut delete mismatch: %+v err=%v", gotDel, err)
	}

	get := StateGet{ReqID: 88, All: true, Key: ""}
	rawGet := EncodeStateGet(get)
	if !bytes.Equal(AppendStateGet(nil, get), rawGet) {
		t.Fatal("AppendStateGet != EncodeStateGet")
	}
	gotGet, err := DecodeStateGet(rawGet)
	if err != nil || gotGet != get {
		t.Fatalf("DecodeStateGet mismatch: %+v err=%v", gotGet, err)
	}

	rep := StateReply{
		ReqID: 88,
		Found: true,
		Entries: []StateEntry{
			{Key: "k1", Value: []byte{1, 2, 3}},
			{Key: "k2", Value: nil},
		},
	}
	rawRep := EncodeStateReply(rep)
	if !bytes.Equal(AppendStateReply(nil, rep), rawRep) {
		t.Fatal("AppendStateReply != EncodeStateReply")
	}
	gotRep, err := DecodeStateReply(rawRep)
	if err != nil || gotRep.ReqID != 88 || !gotRep.Found || len(gotRep.Entries) != 2 ||
		gotRep.Entries[0].Key != "k1" || !bytes.Equal(gotRep.Entries[0].Value, []byte{1, 2, 3}) ||
		gotRep.Entries[1].Key != "k2" || len(gotRep.Entries[1].Value) != 0 {
		t.Fatalf("DecodeStateReply mismatch: %+v err=%v", gotRep, err)
	}

	// Ensure DecodeStateReply copies entry slices rather than aliasing src.
	rawRep[len(rawRep)-1] ^= 0xff
	if _, err := DecodeStatePut(rawPut[:len(rawPut)-1]); err != ErrBadPayload {
		t.Fatalf("expected ErrBadPayload on truncated StatePut, got %v", err)
	}
	if _, err := DecodeStateGet(rawGet[:4]); err != ErrBadPayload {
		t.Fatalf("expected ErrBadPayload on truncated StateGet, got %v", err)
	}
	if _, err := DecodeStateReply(rawRep[:15]); err != ErrBadPayload {
		t.Fatalf("expected ErrBadPayload on truncated StateReply, got %v", err)
	}
}

func TestProtoHelloAckHostMonoAndSurfaceTiming(t *testing.T) {
	t.Parallel()
	ack := HelloAck{
		Version:    ProtocolVersion,
		Scale:      2,
		HostMonoNS: 9876543210,
	}
	raw, err := json.Marshal(ack)
	if err != nil {
		t.Fatalf("marshal HelloAck: %v", err)
	}
	gotAck, err := DecodeJSON[HelloAck](raw)
	if err != nil {
		t.Fatalf("decode HelloAck: %v", err)
	}
	if gotAck.HostMonoNS != ack.HostMonoNS {
		t.Fatalf("HostMonoNS = %d, want %d", gotAck.HostMonoNS, ack.HostMonoNS)
	}

	ev := SurfaceEventMsg{
		WinID: 4,
		Event: driver.SurfaceEvent{
			Kind:          driver.SurfaceFrame,
			Paced:         true,
			Timestamp:     123456789 * time.Nanosecond,
			TargetPresent: 140123456 * time.Nanosecond,
			RefreshPeriod: 16666667 * time.Nanosecond,
			X:             11.25,
			Y:             22.5,
		},
	}
	encoded := AppendSurfaceEvent(nil, ev)
	decoded, err := DecodeSurfaceEvent(encoded)
	if err != nil {
		t.Fatalf("DecodeSurfaceEvent: %v", err)
	}
	if decoded.Event.Timestamp != ev.Event.Timestamp ||
		decoded.Event.TargetPresent != ev.Event.TargetPresent ||
		decoded.Event.RefreshPeriod != ev.Event.RefreshPeriod ||
		decoded.Event.X != ev.Event.X || decoded.Event.Y != ev.Event.Y {
		t.Fatalf("timing/position mismatch: got %+v, want %+v", decoded.Event, ev.Event)
	}
	if _, err := DecodeSurfaceEvent(encoded[:156]); err != ErrBadPayload {
		t.Fatalf("expected ErrBadPayload for len=156, got %v", err)
	}
}
