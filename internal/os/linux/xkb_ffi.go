//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"unicode/utf8"

	wlxkb "ekesti.dev/wlx/xkb"

	"ekesti.dev/etch/internal/os/driver"
)

// XKB keysym constants (xkbcommon/xkbcommon-keysyms.h).
const (
	xkbKeySpace       uint32 = 0x0020
	xkbKeyLatin1Start uint32 = 0x00a0
	xkbKeyLatin1End   uint32 = 0x00ff
	xkbKeyISOLeftTab  uint32 = 0xfe20
	xkbKeyBackSpace   uint32 = 0xff08
	xkbKeyTab         uint32 = 0xff09
	xkbKeyReturn      uint32 = 0xff0d
	xkbKeyEscape      uint32 = 0xff1b
	xkbKeyHome        uint32 = 0xff50
	xkbKeyLeft        uint32 = 0xff51
	xkbKeyUp          uint32 = 0xff52
	xkbKeyRight       uint32 = 0xff53
	xkbKeyDown        uint32 = 0xff54
	xkbKeyPageUp      uint32 = 0xff55
	xkbKeyPageDown    uint32 = 0xff56
	xkbKeyEnd         uint32 = 0xff57
	xkbKeyInsert      uint32 = 0xff63
	xkbKeyMenu        uint32 = 0xff67
	xkbKeyKPSpace     uint32 = 0xff80
	xkbKeyKPEnter     uint32 = 0xff8d
	xkbKeyKPHome      uint32 = 0xff95
	xkbKeyKPLeft      uint32 = 0xff96
	xkbKeyKPUp        uint32 = 0xff97
	xkbKeyKPRight     uint32 = 0xff98
	xkbKeyKPDown      uint32 = 0xff99
	xkbKeyKPPageUp    uint32 = 0xff9a
	xkbKeyKPPageDown  uint32 = 0xff9b
	xkbKeyKPEnd       uint32 = 0xff9c
	xkbKeyKPInsert    uint32 = 0xff9e
	xkbKeyKPDelete    uint32 = 0xff9f
	xkbKeyKPMultiply  uint32 = 0xffaa
	xkbKeyKPDivide    uint32 = 0xffaf
	xkbKeyKPOffset    uint32 = 0xff80
	xkbKeyKP0         uint32 = 0xffb0
	xkbKeyKP9         uint32 = 0xffb9
	xkbKeyKPEqual     uint32 = 0xffbd
	xkbKeyF1          uint32 = 0xffbe
	xkbKeyF12         uint32 = 0xffc9
	xkbKeyShiftL      uint32 = 0xffe1
	xkbKeyShiftR      uint32 = 0xffe2
	xkbKeyControlL    uint32 = 0xffe3
	xkbKeyControlR    uint32 = 0xffe4
	xkbKeyMetaL       uint32 = 0xffe7
	xkbKeyMetaR       uint32 = 0xffe8
	xkbKeyAltL        uint32 = 0xffe9
	xkbKeyAltR        uint32 = 0xffea
	xkbKeySuperL      uint32 = 0xffeb
	xkbKeySuperR      uint32 = 0xffec
	xkbKeyHyperL      uint32 = 0xffed
	xkbKeyHyperR      uint32 = 0xffee
	xkbKeyDelete      uint32 = 0xffff
	xkbKeyUnicodeMin  uint32 = 0x01000100
	xkbKeyUnicodeMax  uint32 = 0x0110ffff
	xkbKeyUnicodeMask uint32 = 0x00ffffff
	xkbKeyXF86Back    uint32 = 0x1008ff26
	xkbKeyXF86Fwd     uint32 = 0x1008ff27

	asciiDEL rune = 0x7f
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

func filterPrintableUTF8(s string) string {
	if s == "" {
		return ""
	}
	// Filter ASCII control characters (Ctrl+C, Enter, Backspace, etc.).
	if r, size := utf8.DecodeRuneInString(s); size > 0 && r >= ' ' && r != asciiDEL {
		return s
	}
	return ""
}

// evdevFallbackKey translates raw Linux evdev keycodes when no valid XKB keymap
// is available (e.g. WL_KEYBOARD_KEYMAP_FORMAT_NO_KEYMAP or invalid keymap).
func evdevFallbackKey(evdevKey uint32) (sym uint32, key driver.Key) {
	switch evdevKey {
	case evdevKeyLeftShift:
		return xkbKeyShiftL, driver.KeyUnknown
	case evdevKeyRightShift:
		return xkbKeyShiftR, driver.KeyUnknown
	case evdevKeyLeftCtrl:
		return xkbKeyControlL, driver.KeyUnknown
	case evdevKeyRightCtrl:
		return xkbKeyControlR, driver.KeyUnknown
	case evdevKeyLeftAlt:
		return xkbKeyAltL, driver.KeyUnknown
	case evdevKeyRightAlt:
		return xkbKeyAltR, driver.KeyUnknown
	case evdevKeyLeftMeta:
		return xkbKeySuperL, driver.KeyUnknown
	case evdevKeyRightMeta:
		return xkbKeySuperR, driver.KeyUnknown
	case 1: // KEY_ESC
		return 0, driver.KeyEscape
	case 14: // KEY_BACKSPACE
		return 0, driver.KeyBackspace
	case 15: // KEY_TAB
		return 0, driver.KeyTab
	case 28, 96: // KEY_ENTER, KEY_KPENTER
		return 0, driver.KeyEnter
	case 57: // KEY_SPACE
		return 0, driver.KeySpace
	case 102: // KEY_HOME
		return 0, driver.KeyHome
	case 103: // KEY_UP
		return 0, driver.KeyUp
	case 104: // KEY_PAGEUP
		return 0, driver.KeyPageUp
	case 105: // KEY_LEFT
		return 0, driver.KeyLeft
	case 106: // KEY_RIGHT
		return 0, driver.KeyRight
	case 107: // KEY_END
		return 0, driver.KeyEnd
	case 108: // KEY_DOWN
		return 0, driver.KeyDown
	case 109: // KEY_PAGEDOWN
		return 0, driver.KeyPageDown
	case 110: // KEY_INSERT
		return 0, driver.KeyInsert
	case 111: // KEY_DELETE
		return 0, driver.KeyDelete
	case 127: // KEY_COMPOSE / Menu
		return 0, driver.KeyContextMenu
	}
	if evdevKey >= 59 && evdevKey <= 68 { // F1..F10
		return 0, driver.KeyF1 + driver.Key(evdevKey-59)
	}
	if evdevKey == 87 {
		return 0, driver.KeyF11
	}
	if evdevKey == 88 {
		return 0, driver.KeyF12
	}
	return 0, driver.KeyForScancode(uint16(evdevKey))
}

func translateXKBKey(x *wlxkb.State, evdevKey uint32) (sym uint32, key driver.Key, text string) {
	if !x.Ready() {
		sym, key = evdevFallbackKey(evdevKey)
		return sym, key, ""
	}
	sym = x.KeySym(evdevKey)
	key = keysymToKey(sym, x)
	// Shifted symbol keys (e.g. Shift+1 -> '!', Shift+= -> '+', Shift+/ -> '?')
	// produce a shifted keysym that KeyForRune does not recognize; fall back to
	// the active layout's unshifted (level 0) keysym so shortcuts keep their
	// layout Key while Text still carries the shifted character.
	if key == driver.KeyUnknown && modifierKeysym(sym) == 0 {
		if baseSym := x.BaseKeySym(evdevKey); baseSym != 0 {
			key = keysymToKey(baseSym, x)
		}
	}
	text = filterPrintableUTF8(x.UTF8(evdevKey))
	return sym, key, text
}

// modifierKeysym returns the modifier bit for an XKB modifier keysym, or 0.
func modifierKeysym(sym uint32) driver.Modifiers {
	switch sym {
	case xkbKeyShiftL, xkbKeyShiftR:
		return driver.ModShift
	case xkbKeyControlL, xkbKeyControlR:
		return driver.ModCtrl
	case xkbKeyAltL, xkbKeyAltR, xkbKeyMetaL, xkbKeyMetaR:
		return driver.ModAlt
	case xkbKeySuperL, xkbKeySuperR, xkbKeyHyperL, xkbKeyHyperR:
		return driver.ModSuper
	default:
		return 0
	}
}

// keysymToKey maps XKB keysyms to driver.Key.
func keysymToKey(sym uint32, x *wlxkb.State) driver.Key {
	// Printable ASCII keysyms map 1:1 to Unicode runes with zero FFI overhead.
	if sym >= '!' && sym <= '~' {
		return driver.KeyForRune(rune(sym))
	}
	switch sym {
	case xkbKeySpace, xkbKeyKPSpace:
		return driver.KeySpace
	case xkbKeyReturn, xkbKeyKPEnter:
		return driver.KeyEnter
	case xkbKeyEscape:
		return driver.KeyEscape
	case xkbKeyBackSpace:
		return driver.KeyBackspace
	case xkbKeyTab, xkbKeyISOLeftTab:
		return driver.KeyTab
	case xkbKeyDelete, xkbKeyKPDelete:
		return driver.KeyDelete
	case xkbKeyInsert, xkbKeyKPInsert:
		return driver.KeyInsert
	case xkbKeyHome, xkbKeyKPHome:
		return driver.KeyHome
	case xkbKeyEnd, xkbKeyKPEnd:
		return driver.KeyEnd
	case xkbKeyPageUp, xkbKeyKPPageUp:
		return driver.KeyPageUp
	case xkbKeyPageDown, xkbKeyKPPageDown:
		return driver.KeyPageDown
	case xkbKeyLeft, xkbKeyKPLeft:
		return driver.KeyLeft
	case xkbKeyRight, xkbKeyKPRight:
		return driver.KeyRight
	case xkbKeyUp, xkbKeyKPUp:
		return driver.KeyUp
	case xkbKeyDown, xkbKeyKPDown:
		return driver.KeyDown
	case xkbKeyMenu:
		return driver.KeyContextMenu
	case xkbKeyKPEqual:
		return driver.KeyForRune('=')
	case xkbKeyXF86Back:
		return driver.KeyBack
	case xkbKeyXF86Fwd:
		return driver.KeyForward
	}
	if sym >= xkbKeyF1 && sym <= xkbKeyF12 {
		return driver.KeyF1 + driver.Key(sym-xkbKeyF1)
	}
	if sym >= xkbKeyKP0 && sym <= xkbKeyKP9 {
		return driver.Key0 + driver.Key(sym-xkbKeyKP0)
	}
	if sym >= xkbKeyKPMultiply && sym <= xkbKeyKPDivide {
		return driver.KeyForRune(rune(sym - xkbKeyKPOffset))
	}
	// Latin-1 and direct Unicode keysyms also map directly without FFI.
	if sym >= xkbKeyLatin1Start && sym <= xkbKeyLatin1End {
		return driver.KeyForRune(rune(sym))
	}
	if sym >= xkbKeyUnicodeMin && sym <= xkbKeyUnicodeMax {
		return driver.KeyForRune(rune(sym & xkbKeyUnicodeMask))
	}
	// Keysyms below 0x0100 or in the non-character XKB/XF86 range (>= 0xfe00)
	// never map to additional printable runes beyond those handled above.
	if sym < 0x0100 || sym >= 0xfe00 {
		return driver.KeyUnknown
	}
	if r := x.KeySymToUTF32(sym); r != 0 {
		return driver.KeyForRune(r)
	}
	return driver.KeyUnknown
}
