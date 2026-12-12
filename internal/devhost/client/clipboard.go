package client

import (
	"encoding/json"

	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

func transferToWire(data transfer.Data) ([]proto.DragItemWire, error) {
	src := data.Items()
	wire := make([]proto.DragItemWire, 0, len(src))
	for _, it := range src {
		fmap := make(map[transfer.Format][]byte)
		for _, f := range it.Formats() {
			b, err := it.Read(f)
			if err != nil {
				return nil, err
			}
			fmap[f] = b
		}
		wire = append(wire, proto.DragItemWire{Formats: fmap})
	}
	return wire, nil
}

type remoteClipboard struct{ b *Backend }

func (b *Backend) Clipboard() driver.Clipboard             { return remoteClipboard{b} }
func (remoteClipboard) WatchChanges(func()) (func(), error) { return func() {}, driver.ErrUnsupported }

func (c remoteClipboard) ReadData(formats []transfer.Format) (transfer.Data, error) {
	rep, err := c.b.callRPC(proto.HostRPCReq{Op: "clip.read_data", Arg: mustRawJSON(formats)})
	if err = rpcErrFrom(rep, err); err != nil {
		return transfer.Data{}, err
	}
	var wire []proto.DragItemWire
	_ = json.Unmarshal(rep.Data, &wire)
	items := make([]transfer.Item, 0, len(wire))
	for _, wi := range wire {
		reps := make([]transfer.Representation, 0, len(wi.Formats))
		for fk, data := range wi.Formats {
			reps = append(reps, transfer.Bytes(fk, data))
		}
		items = append(items, transfer.NewItem(reps...))
	}
	return transfer.New(items...), nil
}

func (c remoteClipboard) WriteData(data transfer.Data, concealed bool, released func()) error {
	wire, err := transferToWire(data)
	if err != nil {
		return err
	}
	if err := c.b.rpcErr("clip.write_data", proto.HostRPCReq{Bool: concealed, Arg: mustRawJSON(wire)}); err != nil {
		return err
	}
	if released != nil {
		released()
	}
	return nil
}

func (c remoteClipboard) Formats() []transfer.Format {
	rep, err := c.b.callRPC(proto.HostRPCReq{Op: "clip.transfer_formats"})
	if err != nil {
		return nil
	}
	var out []transfer.Format
	_ = json.Unmarshal(rep.Data, &out)
	return out
}

func (c remoteClipboard) Flush() error                { return c.b.rpcErr("clip.flush", proto.HostRPCReq{}) }
func (c remoteClipboard) Close()                      { c.b.rpcVoid("clip.close", proto.HostRPCReq{}) }
func (c remoteClipboard) ReadText() string            { return c.b.rpcStr("clip.read_text", proto.HostRPCReq{}) }
func (c remoteClipboard) WriteText(t string)          { c.b.rpcVoid("clip.write_text", proto.HostRPCReq{Text: t}) }
func (c remoteClipboard) ReadHTML() string            { return c.b.rpcStr("clip.read_html", proto.HostRPCReq{}) }
func (c remoteClipboard) WriteHTML(m string)          { c.b.rpcVoid("clip.write_html", proto.HostRPCReq{Text: m}) }
func (c remoteClipboard) ReadImage() []byte           { rep, _ := c.b.callRPC(proto.HostRPCReq{Op: "clip.read_image"}); return rep.Bytes }
func (c remoteClipboard) WriteImage(png []byte) error { return c.b.rpcErr("clip.write_image", proto.HostRPCReq{Bytes: png}) }
func (c remoteClipboard) Clear()                      { c.b.rpcVoid("clip.clear", proto.HostRPCReq{}) }
func (c remoteClipboard) AvailableFormats() []string  { return c.b.rpcStrs("clip.available_formats", proto.HostRPCReq{}) }
