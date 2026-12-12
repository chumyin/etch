//go:build !darwin && !ios

package input

// ModPrimary is the platform's primary shortcut modifier (Command on macOS/iOS, Control elsewhere).
const ModPrimary = ModCtrl
