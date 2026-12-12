// Package macos provides macOS-only OS escape hatches for Etch apps:
// Dock icon and menu control (Dock), application activation policy
// (ActivationPolicy, CurrentActivationPolicy, SetActivationPolicy),
// macOS Vibrancy and Liquid Glass window material constants (Vibrancy*),
// and private AppKit window appearance SPI (SetWindowActiveAppearance).
//
// This package is also the home for future zero-copy L0 IOSurface and
// MTLTexture interop. All symbols compile cleanly on all operating systems.
package macos
