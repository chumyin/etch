//go:build darwin && !ios

package macos

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var (
	glassOnce      sync.Once
	glassSupported bool
)

// GlassSupported reports whether the running macOS runtime provides AppKit's
// NSGlassEffectView (macOS 26+ Liquid Glass).
func GlassSupported() bool {
	glassOnce.Do(func() {
		_, _ = purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		glassSupported = objc.GetClass("NSGlassEffectView") != 0
	})
	return glassSupported
}
