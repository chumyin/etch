package windows

import (
	"errors"
	"slices"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

// ThumbButton is a button of a window's taskbar thumbnail toolbar (Windows).
type ThumbButton struct {
	Icon     []byte
	ToolTip  string
	Disabled bool
	Hidden   bool
	Click    func(b *ThumbButton, win *etch.Window)
}

// SetThumbBar sets win's taskbar thumbnail toolbar (Windows).
func SetThumbBar(win *etch.Window, buttons []ThumbButton) error {
	if win == nil || win.IsDestroyed() {
		return etch.ErrWindowClosed
	}
	if len(buttons) == 0 {
		return errors.New("etch: a thumbnail toolbar takes one or more buttons")
	}
	if len(buttons) > 7 {
		return errors.New("etch: a thumbnail toolbar takes at most 7 buttons")
	}
	prev := host.WindowThumbButtons(win)
	updating := len(prev) != 0
	if updating && len(buttons) != len(prev) {
		return errors.New("etch: the buttons of a thumbnail toolbar cannot change once they are set")
	}
	updated := make([]ThumbButton, len(buttons))
	native := make([]driver.ThumbButton, len(buttons))
	for i, b := range buttons {
		switch {
		case len(b.Icon) > 0:
			b.Icon = slices.Clone(b.Icon)
		case updating:
			b.Icon = prev[i].Icon
		default:
			return errors.New("etch: a thumbnail toolbar button needs an icon")
		}
		updated[i] = b
		native[i] = driver.ThumbButton{
			Icon:     b.Icon,
			ToolTip:  b.ToolTip,
			Disabled: b.Disabled,
			Hidden:   b.Hidden,
		}
	}
	return host.SetWindowThumbBar(win, native, func(id int) {
		if id >= 0 && id < len(updated) && updated[id].Click != nil {
			updated[id].Click(&updated[id], win)
		}
	})
}
