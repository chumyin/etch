//go:build !windows || (!amd64 && !arm64)

package windows

// D3D12Device returns 0 on non-Windows platforms.
func D3D12Device() uintptr { return 0 }

// D3D12CommandQueue returns 0 on non-Windows platforms.
func D3D12CommandQueue() uintptr { return 0 }

// D3D12Handles returns false on non-Windows platforms.
func D3D12Handles() (D3D12Context, bool) { return D3D12Context{}, false }

// CreateSharedTextureBGRA returns a zero SharedTexture on non-Windows platforms.
func CreateSharedTextureBGRA(_, _ int) SharedTexture { return SharedTexture{} }

// CreateSharedTextureRGBA returns a zero SharedTexture on non-Windows platforms.
func CreateSharedTextureRGBA(_, _ int) SharedTexture { return SharedTexture{} }

// ReleaseSharedTexture is a no-op on non-Windows platforms.
func ReleaseSharedTexture(_ SharedTexture) {}
