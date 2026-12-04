//go:build windows && (amd64 || arm64)

package windows

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

func TestPhysicalKeyDoesNotEscapeIME(t *testing.T) {
	// IMEs (including Korean and Japanese) own VK_PROCESSKEY events.
	// Their scan codes must not turn back into application keys, even on
	// release or repeat. VK_PACKET likewise carries injected Unicode text.
	for _, vk := range []uintptr{vkProcessKey, vkPacket} {
		for _, flags := range []uintptr{0, 1 << 30, 1<<30 | 1<<31} {
			for _, release := range []bool{false, true} {
				k, physical, ok := keyAndPosition(vk, 31<<16|flags, release, driver.ModCtrl|driver.ModAlt)
				if ok || k != driver.KeyUnknown || physical != driver.KeyUnknown {
					t.Errorf("vk=%#x flags=%#x release=%v: (%v, %v, %v), want no key", vk, flags, release, k, physical, ok)
				}
			}
		}
	}
}

func TestPhysicalKeyDistinguishesKeypadSlash(t *testing.T) {
	for _, release := range []bool{false, true} {
		for _, tc := range []struct {
			vk, flags uintptr
			physical  driver.Key
		}{
			{0xBF, 0, driver.KeySlash},
			{0x6F, 1 << 24, driver.KeyUnknown},
		} {
			k, physical, ok := keyAndPosition(tc.vk, 53<<16|tc.flags, release, 0)
			if !ok || k != driver.KeySlash || physical != tc.physical {
				t.Errorf("vk=%#x release=%v: (%v, %v, %v), want (%v, %v, true)", tc.vk, release, k, physical, ok, driver.KeySlash, tc.physical)
			}
		}
	}
}

func TestKeyAndPosition(t *testing.T) {
	for _, tc := range []struct {
		name          string
		vk, scan      uintptr
		mods          driver.Modifiers
		release       bool
		key, physical driver.Key
		ok            bool
	}{
		{"Russian VK_S already identifies S", 'S', 31, driver.ModCtrl, false, driver.KeyS, driver.KeyS, true},
		{"known layout key wins over position", 'Z', 21, driver.ModCtrl, false, driver.KeyZ, driver.KeyY, true},
		{"unknown layout chord", 0xDF, 41, driver.ModCtrl, false, driver.KeyUnknown, driver.KeyBackquote, true},
		{"unknown layout ordinary typing", 0xDF, 41, 0, false, driver.KeyUnknown, driver.KeyBackquote, false},
		{"unknown layout shifted typing", 0xDF, 41, driver.ModShift, false, driver.KeyUnknown, driver.KeyBackquote, false},
		{"release after modifiers lifted", 0xDF, 41, 0, true, driver.KeyUnknown, driver.KeyBackquote, true},
		{"unmapped scan code", 0xDF, 0, driver.ModCtrl, false, driver.KeyUnknown, driver.KeyUnknown, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, physical, ok := keyAndPosition(tc.vk, tc.scan<<16, tc.release, tc.mods)
			if key != tc.key || physical != tc.physical || ok != tc.ok {
				t.Fatalf("got (%v, %v, %v), want (%v, %v, %v)", key, physical, ok, tc.key, tc.physical, tc.ok)
			}
		})
	}
}

func TestKeyCodeOfMessage(t *testing.T) {
	const extended = 1 << 24
	for _, c := range []struct {
		vk, lp uintptr
		want   driver.KeyCode
	}{
		{vkShift, 0x2A << 16, driver.CodeShiftLeft},
		{vkShift, 0x36 << 16, driver.CodeShiftRight},
		{vkControl, 0x1D << 16, driver.CodeControlLeft},
		{vkControl, 0x1D<<16 | extended, driver.CodeControlRight},
		{vkMenu, 0x38 << 16, driver.CodeAltLeft},
		{vkMenu, 0x38<<16 | extended, driver.CodeAltRight},
		{vkLWin, 0x5B<<16 | extended, driver.CodeSuperLeft},
		{0x14, 0x3A << 16, driver.CodeCapsLock},
		{0x2C, 0x37<<16 | extended, driver.CodePrintScreen},
		{0x90, 0x45<<16 | extended, driver.CodeNumLock},
		{0x13, 0x45 << 16, driver.CodePause},
		{0xE2, 0x56 << 16, driver.CodeIntlBackslash},
		// Input methods and injected text keep the key from the application.
		{vkProcessKey, 0x1E << 16, driver.CodeUnknown},
		{vkPacket, 0x1E << 16, driver.CodeUnknown},
	} {
		if got := keyCode(c.vk, c.lp); got != c.want {
			t.Errorf("vk %#x, lp %#x: got %#x, want %#x", c.vk, c.lp, got, c.want)
		}
	}
}
