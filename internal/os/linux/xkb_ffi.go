//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"fmt"
	"runtime"
	"sync"
	"unicode/utf8"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/internal/os/driver"
)

type xkbLib struct {
	contextNew       func(flags uint32) uintptr
	contextUnref     func(ctx uintptr)
	keymapNewFromStr func(ctx uintptr, str *byte, format, flags uint32) uintptr
	keymapUnref      func(km uintptr)
	keymapKeyRepeats func(km uintptr, key uint32) int32
	stateNew         func(km uintptr) uintptr
	stateUnref       func(st uintptr)
	stateUpdateMask  func(st uintptr, dep, lat, lock, depL, latL, lockL uint32) uint32
	stateGetOneSym   func(st uintptr, key uint32) uint32
	stateGetUTF8     func(st uintptr, key uint32, buf *byte, size uintptr) int32
	stateModActive   func(st uintptr, name *byte, typ uint32) int32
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
		purego.RegisterLibFunc(&x.stateNew, h, "xkb_state_new")
		purego.RegisterLibFunc(&x.stateUnref, h, "xkb_state_unref")
		purego.RegisterLibFunc(&x.stateUpdateMask, h, "xkb_state_update_mask")
		purego.RegisterLibFunc(&x.stateGetOneSym, h, "xkb_state_key_get_one_sym")
		purego.RegisterLibFunc(&x.stateGetUTF8, h, "xkb_state_key_get_utf8")
		purego.RegisterLibFunc(&x.stateModActive, h, "xkb_state_mod_name_is_active")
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

func (x *xkbState) translate(evdevKey uint32) (key driver.Key, text string) {
	if x == nil || x.state == 0 {
		return evdevToKey(evdevKey), ""
	}
	xkbCode := evdevKey + 8
	sym := x.lib.stateGetOneSym(x.state, xkbCode)
	key = keysymToKey(sym)
	if key == driver.KeyUnknown {
		key = evdevToKey(evdevKey)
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
	return key, text
}

// keysymToKey maps X11/XKB keysyms to driver.Key.
func keysymToKey(sym uint32) driver.Key {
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
	case 0xffbe:
		return driver.KeyF1
	case 0xffbf:
		return driver.KeyF2
	case 0xffc0:
		return driver.KeyF3
	case 0xffc1:
		return driver.KeyF4
	case 0xffc2:
		return driver.KeyF5
	case 0xffc3:
		return driver.KeyF6
	case 0xffc4:
		return driver.KeyF7
	case 0xffc5:
		return driver.KeyF8
	case 0xffc6:
		return driver.KeyF9
	case 0xffc7:
		return driver.KeyF10
	case 0xffc8:
		return driver.KeyF11
	case 0xffc9:
		return driver.KeyF12
	case 0xff67:
		return driver.KeyContextMenu
	case 0x1008ff26:
		return driver.KeyBack
	case 0x1008ff27:
		return driver.KeyForward
	}
	if sym >= 0x20 && sym <= 0x7e {
		return driver.KeyForRune(rune(sym))
	}
	return driver.KeyUnknown
}

// evdevToKey maps Linux evdev keycodes (input-event-codes.h) to physical driver.Key.
func evdevToKey(code uint32) driver.Key {
	switch code {
	case 1:
		return driver.KeyEscape
	case 2:
		return driver.Key1
	case 3:
		return driver.Key2
	case 4:
		return driver.Key3
	case 5:
		return driver.Key4
	case 6:
		return driver.Key5
	case 7:
		return driver.Key6
	case 8:
		return driver.Key7
	case 9:
		return driver.Key8
	case 10:
		return driver.Key9
	case 11:
		return driver.Key0
	case 12:
		return driver.KeyMinus
	case 13:
		return driver.KeyEqual
	case 14:
		return driver.KeyBackspace
	case 15:
		return driver.KeyTab
	case 16:
		return driver.KeyQ
	case 17:
		return driver.KeyW
	case 18:
		return driver.KeyE
	case 19:
		return driver.KeyR
	case 20:
		return driver.KeyT
	case 21:
		return driver.KeyY
	case 22:
		return driver.KeyU
	case 23:
		return driver.KeyI
	case 24:
		return driver.KeyO
	case 25:
		return driver.KeyP
	case 26:
		return driver.KeyBracketLeft
	case 27:
		return driver.KeyBracketRight
	case 28, 96:
		return driver.KeyEnter
	case 30:
		return driver.KeyA
	case 31:
		return driver.KeyS
	case 32:
		return driver.KeyD
	case 33:
		return driver.KeyF
	case 34:
		return driver.KeyG
	case 35:
		return driver.KeyH
	case 36:
		return driver.KeyJ
	case 37:
		return driver.KeyK
	case 38:
		return driver.KeyL
	case 39:
		return driver.KeySemicolon
	case 40:
		return driver.KeyQuote
	case 41:
		return driver.KeyBackquote
	case 43:
		return driver.KeyBackslash
	case 44:
		return driver.KeyZ
	case 45:
		return driver.KeyX
	case 46:
		return driver.KeyC
	case 47:
		return driver.KeyV
	case 48:
		return driver.KeyB
	case 49:
		return driver.KeyN
	case 50:
		return driver.KeyM
	case 51:
		return driver.KeyComma
	case 52:
		return driver.KeyPeriod
	case 53:
		return driver.KeySlash
	case 57:
		return driver.KeySpace
	case 59:
		return driver.KeyF1
	case 60:
		return driver.KeyF2
	case 61:
		return driver.KeyF3
	case 62:
		return driver.KeyF4
	case 63:
		return driver.KeyF5
	case 64:
		return driver.KeyF6
	case 65:
		return driver.KeyF7
	case 66:
		return driver.KeyF8
	case 67:
		return driver.KeyF9
	case 68:
		return driver.KeyF10
	case 87:
		return driver.KeyF11
	case 88:
		return driver.KeyF12
	case 102:
		return driver.KeyHome
	case 103:
		return driver.KeyUp
	case 104:
		return driver.KeyPageUp
	case 105:
		return driver.KeyLeft
	case 106:
		return driver.KeyRight
	case 107:
		return driver.KeyEnd
	case 108:
		return driver.KeyDown
	case 109:
		return driver.KeyPageDown
	case 110:
		return driver.KeyInsert
	case 111:
		return driver.KeyDelete
	case 127:
		return driver.KeyContextMenu
	case 158:
		return driver.KeyBack
	case 159:
		return driver.KeyForward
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

var _ = unsafe.Pointer(nil)
