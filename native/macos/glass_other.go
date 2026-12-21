//go:build !darwin || ios

package macos

// GlassSupported reports whether macOS 26+ Liquid Glass (NSGlassEffectView) is
// available on the current platform (always false on non-macOS platforms).
func GlassSupported() bool { return false }
