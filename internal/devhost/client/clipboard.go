package client

import (
	"errors"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

type remoteClipboard struct {
	b *Backend
}

func (b *Backend) Clipboard() driver.Clipboard {
	return &remoteClipboard{b: b}
}

func (c *remoteClipboard) query(req proto.ClipboardReq) (proto.ClipboardReply, error) {
	if c == nil || c.b == nil {
		return proto.ClipboardReply{}, errClosed
	}
	return c.b.queryClipboard(req)
}

func (c *remoteClipboard) WatchChanges(func()) (func(), error) {
	return func() {}, driver.ErrUnsupported
}

func (c *remoteClipboard) ReadData(formats []transfer.Format) (transfer.Data, error) {
	rep, err := c.query(proto.ClipboardReq{Op: "read_data", Formats: formats})
	if err != nil {
		return transfer.Data{}, err
	}
	if rep.Err != "" {
		return transfer.Data{}, errors.New(rep.Err)
	}
	items := make([]transfer.Item, 0, len(rep.Items))
	for _, wi := range rep.Items {
		reps := make([]transfer.Representation, 0, len(wi.Formats))
		for fk, data := range wi.Formats {
			reps = append(reps, transfer.Bytes(fk, data))
		}
		items = append(items, transfer.NewItem(reps...))
	}
	return transfer.New(items...), nil
}

func (c *remoteClipboard) WriteData(data transfer.Data, concealed bool, released func()) error {
	items := data.Items()
	wireItems := make([]proto.DragItemWire, 0, len(items))
	for _, it := range items {
		fmap := make(map[transfer.Format][]byte)
		for _, f := range it.Formats() {
			if b, err := it.Read(f); err == nil {
				fmap[f] = b
			}
		}
		wireItems = append(wireItems, proto.DragItemWire{Formats: fmap})
	}
	rep, err := c.query(proto.ClipboardReq{
		Op:        "write_data",
		Concealed: concealed,
		Items:     wireItems,
	})
	if err != nil {
		return err
	}
	if rep.Err != "" {
		return errors.New(rep.Err)
	}
	if released != nil {
		// Host copied representations into native pasteboard; safe to release Process B handles.
		released()
	}
	return nil
}

func (c *remoteClipboard) Formats() []transfer.Format {
	rep, err := c.query(proto.ClipboardReq{Op: "transfer_formats"})
	if err != nil {
		return nil
	}
	return rep.TransferFormats
}

func (c *remoteClipboard) Flush() error {
	rep, err := c.query(proto.ClipboardReq{Op: "flush"})
	if err != nil {
		return err
	}
	if rep.Err != "" {
		return errors.New(rep.Err)
	}
	return nil
}

func (c *remoteClipboard) Close() {
	_, _ = c.query(proto.ClipboardReq{Op: "close"})
}

func (c *remoteClipboard) ReadText() string {
	rep, err := c.query(proto.ClipboardReq{Op: "read_text"})
	if err != nil {
		return ""
	}
	return rep.Text
}

func (c *remoteClipboard) WriteText(text string) {
	_, _ = c.query(proto.ClipboardReq{Op: "write_text", Text: text})
}

func (c *remoteClipboard) ReadHTML() string {
	rep, err := c.query(proto.ClipboardReq{Op: "read_html"})
	if err != nil {
		return ""
	}
	return rep.Text
}

func (c *remoteClipboard) WriteHTML(markup string) {
	_, _ = c.query(proto.ClipboardReq{Op: "write_html", Text: markup})
}

func (c *remoteClipboard) ReadImage() []byte {
	rep, err := c.query(proto.ClipboardReq{Op: "read_image"})
	if err != nil {
		return nil
	}
	return rep.Bytes
}

func (c *remoteClipboard) WriteImage(png []byte) error {
	rep, err := c.query(proto.ClipboardReq{Op: "write_image", Bytes: png})
	if err != nil {
		return err
	}
	if rep.Err != "" {
		return errors.New(rep.Err)
	}
	return nil
}

func (c *remoteClipboard) Clear() {
	_, _ = c.query(proto.ClipboardReq{Op: "clear"})
}

func (c *remoteClipboard) AvailableFormats() []string {
	rep, err := c.query(proto.ClipboardReq{Op: "available_formats"})
	if err != nil {
		return nil
	}
	return rep.Formats
}

var _ = atomic.Uint64{}

func (b *Backend) queryClipboard(req proto.ClipboardReq) (proto.ClipboardReply, error) {
	if b == nil || b.closed.Load() {
		return proto.ClipboardReply{}, errClosed
	}
	ch := make(chan proto.ClipboardReply, 1)
	b.clipMu.Lock()
	if b.clipWait == nil {
		b.clipWait = make(map[uint64]chan proto.ClipboardReply)
	}
	b.nextClipReq++
	req.ReqID = b.nextClipReq
	b.clipWait[req.ReqID] = ch
	b.clipMu.Unlock()

	if err := b.writeJSON(proto.MsgClipboardReq, req); err != nil {
		b.clipMu.Lock()
		delete(b.clipWait, req.ReqID)
		b.clipMu.Unlock()
		return proto.ClipboardReply{}, err
	}

	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	select {
	case rep, ok := <-ch:
		if !ok {
			return proto.ClipboardReply{}, errClosed
		}
		return rep, nil
	case <-b.quitCh:
		b.clipMu.Lock()
		delete(b.clipWait, req.ReqID)
		b.clipMu.Unlock()
		return proto.ClipboardReply{}, errClosed
	case <-t.C:
		b.clipMu.Lock()
		delete(b.clipWait, req.ReqID)
		b.clipMu.Unlock()
		return proto.ClipboardReply{}, errors.New("devhost/client: clipboard query timed out")
	}
}
