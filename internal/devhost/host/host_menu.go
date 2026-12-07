package host

import (
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
)

func (h *Host) applyPopupMenuOnMain(sess *clientSession, req proto.PopupMenuReq) {
	if h.getActiveSession() != sess || req.Menu == nil {
		return
	}
	var win driver.Window
	if req.WinID != 0 {
		win = h.win
	}
	h.b.PopupMenu(req.Menu, win, req.Pos)
}

func (h *Host) applySetAppMenuOnMain(sess *clientSession, req proto.SetAppMenuReq) {
	if h.getActiveSession() != sess {
		return
	}
	h.b.SetApplicationMenu(req.Menu)
}

func (h *Host) applySetWindowMenuOnMain(sess *clientSession, req proto.SetWindowMenuReq) {
	if h.getActiveSession() != sess || h.win == nil {
		return
	}
	h.win.SetMenu(req.Menu)
}

func (h *Host) applyUpdateMenuItemOnMain(sess *clientSession, req proto.UpdateMenuItemReq) {
	if h.getActiveSession() != sess || req.Item == nil {
		return
	}
	h.b.UpdateMenuItem(req.Item)
}

func (h *Host) sendMenuClick(winID uint32, itemID int) {
	sess := h.getActiveSession()
	if sess == nil {
		return
	}
	_ = sess.writeJSON(proto.MsgMenuClick, proto.MenuClickMsg{
		WinID:  winID,
		ItemID: itemID,
	})
}
