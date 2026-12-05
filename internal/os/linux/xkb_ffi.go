//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"unicode/utf8"

	"github.com/ekesti/wlx/proto/wp"
	wlxkb "github.com/ekesti/wlx/xkb"

	"github.com/ekesti/etch/internal/os/driver"
)

func xkbModsToDriver(m wlxkb.Modifiers) driver.Modifiers {
	var out driver.Modifiers
	if m&wlxkb.ModShift != 0 {
		out |= driver.ModShift
	}
	if m&wlxkb.ModCtrl != 0 {
		out |= driver.ModCtrl
	}
	if m&wlxkb.ModAlt != 0 {
		out |= driver.ModAlt
	}
	if m&wlxkb.ModSuper != 0 {
		out |= driver.ModSuper
	}
	return out
}

func translateXKBKey(x *wlxkb.State, evdevKey uint32) (sym uint32, key driver.Key, text string) {
	if !x.Ready() {
		return 0, driver.KeyForScancode(uint16(evdevKey)), ""
	}
	sym = x.KeySym(evdevKey)
	key = keysymToKey(sym, x)
	// Shifted symbol keys (e.g. Shift+1 -> '!', Shift+= -> '+', Shift+/ -> '?')
	// produce a shifted keysym that KeyForRune does not recognize; fall back to
	// the active layout's unshifted (level 0) keysym so shortcuts like Shift+/
	// and Ctrl+Shift+= keep their layout Key while Text still carries the shifted char.
	if key == driver.KeyUnknown && modifierKeysym(sym) == 0 {
		if baseSym := x.BaseKeySym(evdevKey); baseSym != 0 {
			key = keysymToKey(baseSym, x)
		}
	}
	if s := x.UTF8(evdevKey); s != "" {
		// Filter ASCII control characters (Ctrl+C, Enter, Backspace, etc.).
		if r, size := utf8.DecodeRuneInString(s); size > 0 && r >= 0x20 && r != 0x7f {
			text = s
		}
	}
	return sym, key, text
}

// modifierKeysym returns the modifier bit for an XKB modifier keysym, or 0.
func modifierKeysym(sym uint32) driver.Modifiers {
	switch sym {
	case 0xffe1, 0xffe2: // Shift_L, Shift_R
		return driver.ModShift
	case 0xffe3, 0xffe4: // Control_L, Control_R
		return driver.ModCtrl
	case 0xffe9, 0xffea, 0xffe7, 0xffe8: // Alt_L, Alt_R, Meta_L, Meta_R
		return driver.ModAlt
	case 0xffeb, 0xffec, 0xffed, 0xffee: // Super_L, Super_R, Hyper_L, Hyper_R
		return driver.ModSuper
	}
	return 0
}

// keysymToKey maps XKB keysyms to driver.Key.
func keysymToKey(sym uint32, x *wlxkb.State) driver.Key {
	switch sym {
	case 0xff0d, 0xff8d: // Return, KP_Enter
		return driver.KeyEnter
	case 0xff1b:
		return driver.KeyEscape
	case 0xff08:
		return driver.KeyBackspace
	case 0xff09, 0xfe20: // Tab, ISO_Left_Tab
		return driver.KeyTab
	case 0x0020:
		return driver.KeySpace
	case 0xffff, 0xff9f:
		return driver.KeyDelete
	case 0xff63, 0xff9e:
		return driver.KeyInsert
	case 0xff50, 0xff95:
		return driver.KeyHome
	case 0xff57, 0xff9c:
		return driver.KeyEnd
	case 0xff55, 0xff9a:
		return driver.KeyPageUp
	case 0xff56, 0xff9b:
		return driver.KeyPageDown
	case 0xff51, 0xff96:
		return driver.KeyLeft
	case 0xff53, 0xff98:
		return driver.KeyRight
	case 0xff52, 0xff97:
		return driver.KeyUp
	case 0xff54, 0xff99:
		return driver.KeyDown
	case 0xff67:
		return driver.KeyContextMenu
	case 0x1008ff26:
		return driver.KeyBack
	case 0x1008ff27:
		return driver.KeyForward
	}
	if sym >= 0xffbe && sym <= 0xffc9 { // F1..F12
		return driver.KeyF1 + driver.Key(sym-0xffbe)
	}
	if sym >= 0xffb0 && sym <= 0xffb9 { // KP_0..KP_9
		return driver.Key0 + driver.Key(sym-0xffb0)
	}
	if r := x.KeySymToUTF32(sym); r != 0 {
		return driver.KeyForRune(r)
	}
	return driver.KeyUnknown
}

// cursorToShape maps driver.Cursor to wp_cursor_shape_device_v1::shape enum.
func cursorToShape(c driver.Cursor) uint32 {
	switch c {
	case driver.CursorDefault:
		return wp.CursorShapeDeviceV1ShapeDefault
	case driver.CursorContextMenu:
		return wp.CursorShapeDeviceV1ShapeContextMenu
	case driver.CursorHelp:
		return wp.CursorShapeDeviceV1ShapeHelp
	case driver.CursorPointer:
		return wp.CursorShapeDeviceV1ShapePointer
	case driver.CursorProgress:
		return wp.CursorShapeDeviceV1ShapeProgress
	case driver.CursorWait:
		return wp.CursorShapeDeviceV1ShapeWait
	case driver.CursorCell:
		return wp.CursorShapeDeviceV1ShapeCell
	case driver.CursorCrosshair:
		return wp.CursorShapeDeviceV1ShapeCrosshair
	case driver.CursorText:
		return wp.CursorShapeDeviceV1ShapeText
	case driver.CursorVerticalText:
		return wp.CursorShapeDeviceV1ShapeVerticalText
	case driver.CursorAlias:
		return wp.CursorShapeDeviceV1ShapeAlias
	case driver.CursorCopy:
		return wp.CursorShapeDeviceV1ShapeCopy
	case driver.CursorMove:
		return wp.CursorShapeDeviceV1ShapeMove
	case driver.CursorNoDrop:
		return wp.CursorShapeDeviceV1ShapeNoDrop
	case driver.CursorNotAllowed:
		return wp.CursorShapeDeviceV1ShapeNotAllowed
	case driver.CursorGrab:
		return wp.CursorShapeDeviceV1ShapeGrab
	case driver.CursorGrabbing:
		return wp.CursorShapeDeviceV1ShapeGrabbing
	case driver.CursorResizeE:
		return wp.CursorShapeDeviceV1ShapeEResize
	case driver.CursorResizeN:
		return wp.CursorShapeDeviceV1ShapeNResize
	case driver.CursorResizeS:
		return wp.CursorShapeDeviceV1ShapeSResize
	case driver.CursorResizeW:
		return wp.CursorShapeDeviceV1ShapeWResize
	case driver.CursorResizeEW:
		return wp.CursorShapeDeviceV1ShapeEwResize
	case driver.CursorResizeNS:
		return wp.CursorShapeDeviceV1ShapeNsResize
	case driver.CursorResizeNESW:
		return wp.CursorShapeDeviceV1ShapeNeswResize
	case driver.CursorResizeNWSE:
		return wp.CursorShapeDeviceV1ShapeNwseResize
	case driver.CursorResizeColumn:
		return wp.CursorShapeDeviceV1ShapeColResize
	case driver.CursorResizeRow:
		return wp.CursorShapeDeviceV1ShapeRowResize
	case driver.CursorAllScroll:
		return wp.CursorShapeDeviceV1ShapeAllScroll
	case driver.CursorZoomIn:
		return wp.CursorShapeDeviceV1ShapeZoomIn
	case driver.CursorZoomOut:
		return wp.CursorShapeDeviceV1ShapeZoomOut
	default:
		return wp.CursorShapeDeviceV1ShapeDefault
	}
}
