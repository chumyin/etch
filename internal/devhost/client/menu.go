package client

import (
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
)

func (b *Backend) PopupMenu(m *driver.Menu, pw driver.Window, pos *driver.Point) {
	if b == nil || m == nil {
		return
	}
	var winID uint32
	if w, ok := pw.(*remoteWindow); ok && w != nil {
		winID = w.id
	}
	_ = b.writeJSON(proto.MsgPopupMenu, proto.PopupMenuReq{
		WinID: winID,
		Menu:  m,
		Pos:   pos,
	})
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
