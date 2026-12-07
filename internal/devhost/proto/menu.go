package proto

import "github.com/ekesti/etch/internal/os/driver"

// PopupMenuReq asks Process A to show a native OS popup menu anchored on win_id.
type PopupMenuReq struct {
	WinID uint32        `json:"win_id,omitempty"`
	Menu  *driver.Menu  `json:"menu"`
	Pos   *driver.Point `json:"pos,omitempty"`
}

// SetAppMenuReq installs the application-wide native menu bar in Process A.
type SetAppMenuReq struct {
	Menu *driver.Menu `json:"menu"`
}

// SetWindowMenuReq installs a per-window native menu bar in Process A.
type SetWindowMenuReq struct {
	WinID uint32       `json:"win_id"`
	Menu  *driver.Menu `json:"menu"`
}

// UpdateMenuItemReq updates a previously installed native menu item by ID.
type UpdateMenuItemReq struct {
	Item *driver.MenuItem `json:"item"`
}

// MenuClickMsg notifies Process B that the user chose a native menu item ID.
type MenuClickMsg struct {
	WinID  uint32 `json:"win_id,omitempty"`
	ItemID int    `json:"item_id"`
}
