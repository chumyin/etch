// Package macos provides macOS-only OS escape hatches for Etch apps:
// Dock icon and menu control (Dock), application activation policy
// (ActivationPolicy, GetActivationPolicy, SetActivationPolicy), macOS
// Vibrancy and Liquid Glass window materials (Vibrancy, SetVibrancy,
// SetVibrancyTint), and dictionary Look Up popovers (CanShowDefinition,
// ShowDefinition).
//
// This package is also the home for future zero-copy L0 IOSurface and
// MTLTexture interop. All symbols compile cleanly on all operating systems.
package macos
