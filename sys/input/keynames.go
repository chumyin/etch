package input

import "strings"

var keyNames = map[Key]string{
	KeyEnter:        "enter",
	KeyEscape:       "escape",
	KeyBackspace:    "backspace",
	KeyTab:          "tab",
	KeySpace:        "space",
	KeyDelete:       "delete",
	KeyInsert:       "insert",
	KeyHome:         "home",
	KeyEnd:          "end",
	KeyPageUp:       "pageup",
	KeyPageDown:     "pagedown",
	KeyLeft:         "left",
	KeyRight:        "right",
	KeyUp:           "up",
	KeyDown:         "down",
	KeyF1:           "f1",
	KeyF2:           "f2",
	KeyF3:           "f3",
	KeyF4:           "f4",
	KeyF5:           "f5",
	KeyF6:           "f6",
	KeyF7:           "f7",
	KeyF8:           "f8",
	KeyF9:           "f9",
	KeyF10:          "f10",
	KeyF11:          "f11",
	KeyF12:          "f12",
	KeyMinus:        "-",
	KeyEqual:        "=",
	KeyComma:        ",",
	KeyPeriod:       ".",
	KeySlash:        "/",
	KeySemicolon:    ";",
	KeyQuote:        "'",
	KeyBracketLeft:  "[",
	KeyBracketRight: "]",
	KeyBackslash:    "\\",
	KeyBackquote:    "`",
	KeyContextMenu:  "contextmenu",
	Key0:            "0",
	Key1:            "1",
	Key2:            "2",
	Key3:            "3",
	Key4:            "4",
	Key5:            "5",
	Key6:            "6",
	Key7:            "7",
	Key8:            "8",
	Key9:            "9",
	KeyA:            "a",
	KeyB:            "b",
	KeyC:            "c",
	KeyD:            "d",
	KeyE:            "e",
	KeyF:            "f",
	KeyG:            "g",
	KeyH:            "h",
	KeyI:            "i",
	KeyJ:            "j",
	KeyK:            "k",
	KeyL:            "l",
	KeyM:            "m",
	KeyN:            "n",
	KeyO:            "o",
	KeyP:            "p",
	KeyQ:            "q",
	KeyR:            "r",
	KeyS:            "s",
	KeyT:            "t",
	KeyU:            "u",
	KeyV:            "v",
	KeyW:            "w",
	KeyX:            "x",
	KeyY:            "y",
	KeyZ:            "z",
	KeyBack:         "back",
	KeyForward:      "forward",
}

var namedKeys map[string]Key

func init() {
	namedKeys = make(map[string]Key, len(keyNames)+8)
	for k, name := range keyNames {
		namedKeys[name] = k
	}
	namedKeys["return"] = KeyEnter
	namedKeys["esc"] = KeyEscape
	namedKeys["del"] = KeyDelete
	namedKeys["ins"] = KeyInsert
	namedKeys["page_up"] = KeyPageUp
	namedKeys["page_down"] = KeyPageDown
	namedKeys["minus"] = KeyMinus
	namedKeys["equal"] = KeyEqual
	namedKeys["comma"] = KeyComma
	namedKeys["period"] = KeyPeriod
	namedKeys["slash"] = KeySlash
	namedKeys["semicolon"] = KeySemicolon
	namedKeys["quote"] = KeyQuote
	namedKeys["backslash"] = KeyBackslash
	namedKeys["backquote"] = KeyBackquote
	namedKeys["context_menu"] = KeyContextMenu
}

// Name returns the canonical lowercase key name (e.g. "a", "enter", "[", "left").
func (k Key) Name() (string, bool) {
	name, ok := keyNames[k]
	return name, ok
}

// KeyNamed parses a canonical key name (case-insensitive) into a Key.
func KeyNamed(name string) (Key, bool) {
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "" {
		return KeyUnknown, false
	}
	k, ok := namedKeys[s]
	return k, ok
}
