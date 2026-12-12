package client

import (
	"sync"

	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
)

func (b *Backend) PopupMenu(m *driver.Menu, pw driver.Window, pos *driver.Point) {
	if b == nil || m == nil || b.closed.Load() {
		return
	}
	var winID uint32
	if w, ok := pw.(*remoteWindow); ok && w != nil {
		winID = w.id
	}
	done := make(chan struct{})
	var doneOnce sync.Once
	markDone := func() {
		doneOnce.Do(func() { close(done) })
		b.Wake()
	}
	// Route the completion reply through onMain=true (evCh FIFO) so any MsgMenuClick
	// emitted by the host before PopupMenu returns is dispatched on Process B's main
	// thread BEFORE PopupMenu returns and releases caller runtime.KeepAlive(m).
	b.callRPCAsync(proto.HostRPCReq{
		Op:    "menu.popup",
		WinID: winID,
		Arg: mustRawJSON(proto.PopupMenuReq{
			WinID: winID,
			Menu:  m,
			Pos:   pos,
		}),
	}, true, func(proto.HostRPCReply, error) {
		markDone()
	})
	if b.IsMainThread() {
		for {
			select {
			case <-done:
				return
			case <-b.quitCh:
				return
			default:
			}
			b.Step()
		}
	}
	select {
	case <-done:
	case <-b.quitCh:
	}
}

func (b *Backend) SetApplicationMenu(m *driver.Menu) {
	if b == nil {
		return
	}
	_ = b.writeJSON(proto.MsgSetAppMenu, proto.SetAppMenuReq{Menu: m})
}

func (b *Backend) UpdateMenuItem(it *driver.MenuItem) {
	if b == nil || it == nil {
		return
	}
	_ = b.writeJSON(proto.MsgUpdateMenuItem, proto.UpdateMenuItemReq{Item: it})
}

func (b *Backend) handleMenuClick(mc proto.MenuClickMsg) {
	if mc.WinID != 0 {
		if w := b.lookupWindow(mc.WinID); w != nil && w.h != nil {
			w.h.MenuItemClicked(mc.ItemID)
			return
		}
	}
	if b.h != nil {
		b.h.MenuItemClicked(mc.ItemID)
	}
}
