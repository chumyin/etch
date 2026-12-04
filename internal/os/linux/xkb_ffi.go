//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"fmt"
	"runtime"
	"sync"
	"unicode/utf8"

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/internal/os/driver"
)

type xkbLib struct {
	contextNew        func(flags uint32) uintptr
	contextUnref      func(ctx uintptr)
	keymapNewFromStr  func(ctx uintptr, str *byte, format, flags uint32) uintptr
	keymapUnref       func(km uintptr)
	keymapKeyRepeats  func(km uintptr, key uint32) int32
	keymapSymsByLevel func(km uintptr, key, layout, level uint32, symsOut *uintptr) int32
	stateNew          func(km uintptr) uintptr
	stateUnref        func(st uintptr)
	stateUpdateMask   func(st uintptr, dep, lat, lock, depL, latL, lockL uint32) uint32
	stateGetOneSym    func(st uintptr, key uint32) uint32
	stateGetLayout    func(st uintptr, key uint32) uint32
	stateGetUTF8      func(st uintptr, key uint32, buf *byte, size uintptr) int32
	stateModActive    func(st uintptr, name *byte, typ uint32) int32
	keysymToUTF32     func(sym uint32) uint32
}

var (
	xkbOnce   sync.Once
	xkbGlobal *xkbLib
	xkbErr    error
)

func loadXKB() (*xkbLib, error) {
	xkbOnce.Do(func() {
		var h uintptr
		var err error
		for _, name := range []string{"libxkbcommon.so.0", "libxkbcommon.so"} {
			if h, err = purego.Dlopen(name, purego.RTLD_NOW); err == nil {
				break
			}
		}
		if err != nil {
			xkbErr = fmt.Errorf("wayland: cannot load libxkbcommon.so.0: %w", err)
			return
		}
		x := &xkbLib{}
		purego.RegisterLibFunc(&x.contextNew, h, "xkb_context_new")
		purego.RegisterLibFunc(&x.contextUnref, h, "xkb_context_unref")
		purego.RegisterLibFunc(&x.keymapNewFromStr, h, "xkb_keymap_new_from_string")
		purego.RegisterLibFunc(&x.keymapUnref, h, "xkb_keymap_unref")
		purego.RegisterLibFunc(&x.keymapKeyRepeats, h, "xkb_keymap_key_repeats")
		purego.RegisterLibFunc(&x.keymapSymsByLevel, h, "xkb_keymap_key_get_syms_by_level")
		purego.RegisterLibFunc(&x.stateNew, h, "xkb_state_new")
		purego.RegisterLibFunc(&x.stateUnref, h, "xkb_state_unref")
		purego.RegisterLibFunc(&x.stateUpdateMask, h, "xkb_state_update_mask")
		purego.RegisterLibFunc(&x.stateGetOneSym, h, "xkb_state_key_get_one_sym")
		purego.RegisterLibFunc(&x.stateGetLayout, h, "xkb_state_key_get_layout")
		purego.RegisterLibFunc(&x.stateGetUTF8, h, "xkb_state_key_get_utf8")
		purego.RegisterLibFunc(&x.stateModActive, h, "xkb_state_mod_name_is_active")
		purego.RegisterLibFunc(&x.keysymToUTF32, h, "xkb_keysym_to_utf32")
		xkbGlobal = x
	})
	return xkbGlobal, xkbErr
}

type xkbState struct {
	lib    *xkbLib
	ctx    uintptr
	keymap uintptr
	state  uintptr
}

func newXKBState() (*xkbState, error) {
	lib, err := loadXKB()
	if err != nil {
		return nil, err
	}
	ctx := lib.contextNew(0)
	if ctx == 0 {
		return nil, fmt.Errorf("wayland: xkb_context_new failed")
	}
	return &xkbState{lib: lib, ctx: ctx}, nil
}

func (x *xkbState) destroy() {
	if x == nil || x.lib == nil {
		return
	}
	if x.state != 0 {
		x.lib.stateUnref(x.state)
		x.state = 0
	}
	if x.keymap != 0 {
		x.lib.keymapUnref(x.keymap)
		x.keymap = 0
	}
	if x.ctx != 0 {
		x.lib.contextUnref(x.ctx)
		x.ctx = 0
	}
}

func (x *xkbState) setKeymap(raw []byte) {
	if x == nil || x.lib == nil || len(raw) == 0 {
		return
	}
	// Ensure NUL termination.
	buf := raw
	if buf[len(buf)-1] != 0 {
		buf = append(append([]byte(nil), raw...), 0)
	}
	km := x.lib.keymapNewFromStr(x.ctx, &buf[0], 1 /* XKB_KEYMAP_FORMAT_TEXT_V1 */, 0)
	runtime.KeepAlive(buf)
	if km == 0 {
		return
	}
	st := x.lib.stateNew(km)
	if st == 0 {
		x.lib.keymapUnref(km)
		return
	}
	if x.state != 0 {
		x.lib.stateUnref(x.state)
	}
	if x.keymap != 0 {
		x.lib.keymapUnref(x.keymap)
	}
	x.keymap = km
	x.state = st
}

func (x *xkbState) updateModifiers(depressed, latched, locked, group uint32) {
	if x == nil || x.state == 0 {
		return
	}
	x.lib.stateUpdateMask(x.state, depressed, latched, locked, 0, 0, group)
}

var (
	modNameShift   = cstring("Shift")
	modNameControl = cstring("Control")
	modNameAlt     = cstring("Mod1")
	modNameSuper   = cstring("Mod4")
)

func (x *xkbState) modifiers() driver.Modifiers {
	if x == nil || x.state == 0 {
		return 0
	}
	const effective = 8 // XKB_STATE_MODS_EFFECTIVE
	var m driver.Modifiers
	if x.lib.stateModActive(x.state, &modNameShift[0], effective) > 0 {
		m |= driver.ModShift
	}
	if x.lib.stateModActive(x.state, &modNameControl[0], effective) > 0 {
		m |= driver.ModCtrl
	}
	if x.lib.stateModActive(x.state, &modNameAlt[0], effective) > 0 {
		m |= driver.ModAlt
	}
	if x.lib.stateModActive(x.state, &modNameSuper[0], effective) > 0 {
		m |= driver.ModSuper
	}
	return m
}

func (x *xkbState) keyRepeats(evdevKey uint32) bool {
	if x == nil || x.keymap == 0 {
		return true
	}
	return x.lib.keymapKeyRepeats(x.keymap, evdevKey+8) != 0
}

func (x *xkbState) translate(evdevKey uint32) (sym uint32, key driver.Key, text string) {
	if x == nil || x.state == 0 {
		return 0, driver.KeyForScancode(uint16(evdevKey)), ""
	}
	xkbCode := evdevKey + 8
	sym = x.lib.stateGetOneSym(x.state, xkbCode)
	key = keysymToKey(sym, x.lib.keysymToUTF32)
	// Shifted symbol keys (e.g. Shift+1 -> '!', Shift+= -> '+', Shift+/ -> '?')
	// produce a shifted keysym that KeyForRune does not recognize; fall back to
	// the active layout's unshifted (level 0) keysym so shortcuts like Shift+/
	// and Ctrl+Shift+= keep their layout Key while Text still carries the shifted char.
	if key == driver.KeyUnknown && x.keymap != 0 && modifierKeysym(sym) == 0 {
		if layout := x.lib.stateGetLayout(x.state, xkbCode); layout != ^uint32(0) {
			var symsPtr uintptr
			if n := x.lib.keymapSymsByLevel(x.keymap, xkbCode, layout, 0, &symsPtr); n > 0 && symsPtr != 0 {
				baseSym := *(*uint32)(cptr(symsPtr))
				key = keysymToKey(baseSym, x.lib.keysymToUTF32)
			}
		}
	}
	var buf [32]byte
	n := x.lib.stateGetUTF8(x.state, xkbCode, &buf[0], uintptr(len(buf)))
	if n > 0 && int(n) < len(buf) {
		s := string(buf[:n])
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
func keysymToKey(sym uint32, toUTF32 func(uint32) uint32) driver.Key {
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
	if toUTF32 != nil {
		if r := toUTF32(sym); r != 0 {
			return driver.KeyForRune(rune(r))
		}
	} else if sym >= 0x20 && sym <= 0x7e {
		return driver.KeyForRune(rune(sym))
	}
	return driver.KeyUnknown
}

// cursorToShape maps driver.Cursor to wp_cursor_shape_device_v1::shape enum.
func cursorToShape(c driver.Cursor) uint32 {
	switch c {
	case driver.CursorDefault:
		return 1 // default
	case driver.CursorContextMenu:
		return 2
	case driver.CursorHelp:
		return 3
	case driver.CursorPointer:
		return 4
	case driver.CursorProgress:
		return 5
	case driver.CursorWait:
		return 6
	case driver.CursorCell:
		return 7
	case driver.CursorCrosshair:
		return 8
	case driver.CursorText:
		return 9
	case driver.CursorVerticalText:
		return 10
	case driver.CursorAlias:
		return 11
	case driver.CursorCopy:
		return 12
	case driver.CursorMove:
		return 13
	case driver.CursorNoDrop:
		return 14
	case driver.CursorNotAllowed:
		return 15
	case driver.CursorGrab:
		return 16
	case driver.CursorGrabbing:
		return 17
	case driver.CursorResizeE:
		return 18
	case driver.CursorResizeN:
		return 19
	case driver.CursorResizeS:
		return 22
	case driver.CursorResizeW:
		return 25
	case driver.CursorResizeEW:
		return 26
	case driver.CursorResizeNS:
		return 27
	case driver.CursorResizeNESW:
		return 28
	case driver.CursorResizeNWSE:
		return 29
	case driver.CursorResizeColumn:
		return 30
	case driver.CursorResizeRow:
		return 31
	case driver.CursorAllScroll:
		return 32
	case driver.CursorZoomIn:
		return 33
	case driver.CursorZoomOut:
		return 34
	default:
		return 1
	}
}
