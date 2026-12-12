package edit_test

import (
	"runtime"

	"github.com/ekesti/etch/sys/input"
)

// macKeys mirrors kit/edit's platform editing conventions.
const macKeys = runtime.GOOS == "darwin" || runtime.GOOS == "ios"

// primaryMod is the platform shortcut modifier (Cmd on Mac, Ctrl elsewhere).
func primaryMod() input.Modifiers {
	if macKeys {
		return input.ModSuper
	}
	return input.ModCtrl
}

// wordMod is the platform word-move modifier (Option on Mac, Ctrl elsewhere).
func wordMod() input.Modifiers {
	if macKeys {
		return input.ModAlt
	}
	return input.ModCtrl
}
