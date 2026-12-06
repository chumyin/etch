//go:build windows

package windows

import "github.com/ekesti/etch/internal/gpu/d3d11"

// D3D11Handles returns Etch's shared ID3D11Device and ID3D11DeviceContext
// COM pointers for native D3D11/MediaFoundation interop.
func D3D11Handles() (device, context uintptr, ok bool) {
	dev, err := d3d11.SharedDevice()
	if err != nil || dev == nil {
		return 0, 0, false
	}
	return dev.D3D11Device(), dev.D3D11Context(), true
}

// LockD3D11Context acquires Etch's immediate ID3D11DeviceContext mutex.
func LockD3D11Context() {
	if dev, err := d3d11.SharedDevice(); err == nil && dev != nil {
		dev.LockContext()
	}
}

// UnlockD3D11Context releases Etch's immediate ID3D11DeviceContext mutex.
func UnlockD3D11Context() {
	if dev, err := d3d11.SharedDevice(); err == nil && dev != nil {
		dev.UnlockContext()
	}
}
