//go:build !windows

package windows

// D3D11Handles returns false on non-Windows platforms.
func D3D11Handles() (device, context uintptr, ok bool) { return 0, 0, false }

// LockD3D11Context is a no-op on non-Windows platforms.
func LockD3D11Context() {}

// UnlockD3D11Context is a no-op on non-Windows platforms.
func UnlockD3D11Context() {}
