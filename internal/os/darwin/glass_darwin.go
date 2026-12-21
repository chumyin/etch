//go:build darwin && !ios

package darwin

import "ekesti.dev/etch/internal/os/driver"

// NSGlassEffectViewStyle values (AppKit macOS 26.0+).
const (
	glassStyleRegular uintptr = 0 // NSGlassEffectViewStyleRegular
	glassStyleClear   uintptr = 1 // NSGlassEffectViewStyleClear
)

// GlassSupported reports whether the running macOS AppKit runtime exposes
// NSGlassEffectView (macOS 26+ Liquid Glass).
func GlassSupported() bool {
	load()
	return hasClass("NSGlassEffectView")
}

// glassStyleForCompositorMaterial maps a scene/driver CompositorVibrancy
// material ID to an NSGlassEffectViewStyle value.
func glassStyleForCompositorMaterial(mat uint16) (style uintptr, ok bool) {
	switch mat {
	case driver.CompositorMaterialGlassRegular:
		return glassStyleRegular, true
	case driver.CompositorMaterialGlassClear:
		return glassStyleClear, true
	default:
		return 0, false
	}
}

// applyGlassStyle sets NSGlassEffectView.style defensively via respondsToSelector:.
func applyGlassStyle(effect id, style uintptr) bool {
	if !respondsTo(effect, "setStyle:") {
		return false
	}
	send(effect, "setStyle:", style)
	return true
}

// applyGlassCornerRadius sets NSGlassEffectView.cornerRadius defensively via
// respondsToSelector:.
func applyGlassCornerRadius(effect id, radius float64) bool {
	if !respondsTo(effect, "setCornerRadius:") {
		return false
	}
	msgSetFloat(effect, sel("setCornerRadius:"), radius)
	return true
}

// applyGlassTint sets NSGlassEffectView.tintColor defensively via
// respondsToSelector:. Caller must hold an autorelease pool when c != nil.
func applyGlassTint(effect id, c *driver.Color) bool {
	if !respondsTo(effect, "setTintColor:") {
		return false
	}
	var color uintptr
	if c != nil {
		color = uintptr(nsColor(*c))
	}
	send(effect, "setTintColor:", color)
	return true
}

// applyGlassInteractive sets interactive Liquid Glass feedback on an
// NSGlassEffectView. It prefers AppKit's public macOS 27+ setEffectIsInteractive:
// selector and falls back to macOS 26's set_effectIsInteractive: when present.
// Returns false without crashing when neither selector is supported.
func applyGlassInteractive(effect id, interactive bool) bool {
	switch {
	case respondsTo(effect, "setEffectIsInteractive:"):
		send(effect, "setEffectIsInteractive:", boolArg(interactive))
		return true
	case respondsTo(effect, "set_effectIsInteractive:"):
		send(effect, "set_effectIsInteractive:", boolArg(interactive))
		return true
	default:
		return false
	}
}

// configureGlassEffectView applies clarity style, interactive behavior,
// corner radius, and optional tint to an NSGlassEffectView instance using
// defensive respondsToSelector: guards. Caller must hold an autorelease pool.
func configureGlassEffectView(effect id, mat uint16, flags driver.CompositorLayerFlags, radius float64, tint *driver.Color) bool {
	if effect == 0 {
		return false
	}
	style, ok := glassStyleForCompositorMaterial(mat)
	if !ok {
		return false
	}
	applyGlassStyle(effect, style)
	applyGlassInteractive(effect, flags&driver.CompositorFlagGlassInteractive != 0)
	if radius > 0 {
		applyGlassCornerRadius(effect, radius)
	}
	applyGlassTint(effect, tint)
	return true
}
