//go:build darwin && !ios

package darwin

import (
	"runtime"
	"testing"

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/internal/os/driver"
)

func TestKeyAtCodeANSI(t *testing.T) {
	// Carbon Events.h kVK_ANSI_* values.
	want := map[uint16]driver.Key{
		0x00: driver.KeyA, 0x01: driver.KeyS, 0x06: driver.KeyZ, 0x09: driver.KeyV, 0x0B: driver.KeyB,
		0x10: driver.KeyY, 0x2E: driver.KeyM, 0x2D: driver.KeyN, 0x1F: driver.KeyO, 0x23: driver.KeyP,
		0x12: driver.Key1, 0x13: driver.Key2, 0x14: driver.Key3, 0x15: driver.Key4, 0x17: driver.Key5,
		0x16: driver.Key6, 0x1A: driver.Key7, 0x1C: driver.Key8, 0x19: driver.Key9, 0x1D: driver.Key0,
		0x18: driver.KeyEqual, 0x1B: driver.KeyMinus, 0x1E: driver.KeyBracketRight, 0x21: driver.KeyBracketLeft,
		0x27: driver.KeyQuote, 0x29: driver.KeySemicolon, 0x2A: driver.KeyBackslash, 0x2B: driver.KeyComma,
		0x2C: driver.KeySlash, 0x2F: driver.KeyPeriod, 0x32: driver.KeyBackquote,
		// Non-text keys come from macKeys.
		0x24: driver.KeyEnter, 0x31: driver.KeySpace, 0x7B: driver.KeyLeft,
	}
	for code, k := range want {
		if got := keyAtCode(code); got != k {
			t.Errorf("code %#x: got %v, want %v", code, got, k)
		}
	}
	if keyAtCode(0x0A) != driver.KeyUnknown || keyAtCode(0x7F) != driver.KeyUnknown {
		t.Error("unmapped codes must be KeyUnknown")
	}
	// Letters cover all 26 keys exactly once.
	seen := map[driver.Key]bool{}
	for _, k := range ansiKeys {
		if seen[k] {
			t.Errorf("key %v mapped twice", k)
		}
		seen[k] = true
	}
	if len(ansiKeys) != 26+10+11 {
		t.Errorf("ansiKeys has %d entries, want 47", len(ansiKeys))
	}
}

func TestKeyboardLayoutType(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lib, err := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var layoutType func(int16) uint32
	purego.RegisterLibFunc(&layoutType, lib, "KBGetLayoutType")
	// Gestalt.h identifies these keyboard types as third-party ANSI/ISO.
	if got := layoutType(40); got != 0x414E5349 { // kKeyboardANSI
		t.Errorf("ANSI keyboard layout type: got %#x", got)
	}
	if got := layoutType(41); got != macISOLayoutType {
		t.Errorf("ISO keyboard layout type: got %#x", got)
	}
}

func TestKeyAtCodeISO(t *testing.T) {
	// ISO swaps the upper-left key's virtual code with the extra key beside
	// left Shift. The latter has no platform.Key counterpart.
	if got := keyAtCodeForLayout(0x0A, macISOLayoutType); got != driver.KeyBackquote {
		t.Errorf("ISO upper-left key: got %v, want KeyBackquote", got)
	}
	if got := keyAtCodeForLayout(0x32, macISOLayoutType); got != driver.KeyUnknown {
		t.Errorf("ISO extra key: got %v, want KeyUnknown", got)
	}
	if got := keyAtCodeForLayout(0x01, macISOLayoutType); got != driver.KeyS {
		t.Errorf("ISO S key: got %v, want KeyS", got)
	}
	for _, layout := range []uint32{0x414E5349, 0} { // kKeyboardANSI, unknown
		if got := keyAtCodeForLayout(0x32, layout); got != driver.KeyBackquote {
			t.Errorf("layout %#x upper-left key: got %v, want KeyBackquote", layout, got)
		}
		if got := keyAtCodeForLayout(0x0A, layout); got != driver.KeyUnknown {
			t.Errorf("layout %#x ISO-only key: got %v, want KeyUnknown", layout, got)
		}
	}
}

func TestKeyCodeForLayout(t *testing.T) {
	const ansi = 0
	for _, c := range []struct {
		code   uint16
		layout uint32
		want   driver.KeyCode
	}{
		{macANSIGraveCode, ansi, driver.CodeBackquote},
		{macISOSectionCode, ansi, driver.CodeIntlBackslash},
		{macISOSectionCode, macISOLayoutType, driver.CodeBackquote},
		{macANSIGraveCode, macISOLayoutType, driver.CodeIntlBackslash},
		{0x00, macISOLayoutType, driver.CodeKeyA},
	} {
		if got := keyCodeForLayout(c.code, c.layout); got != c.want {
			t.Errorf("code %#x, layout %#x: got %#x, want %#x", c.code, c.layout, got, c.want)
		}
	}
}
